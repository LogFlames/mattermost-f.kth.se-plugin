package notificationfree

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	eventPrefix = "notification_free_event_"
	// membershipChunkSize bounds the work replayed after a crash and how often
	// a channel snapshot is rewritten while a large burst is processed.
	membershipChunkSize = 100
)

type queuedEvent struct {
	Kind      string `json:"kind"`
	ChannelID string `json:"channel_id"`
	UserID    string `json:"user_id,omitempty"`
	Initial   bool   `json:"initial,omitempty"`
	Admin     bool   `json:"admin,omitempty"`
}

type eventRecord struct {
	key string
	queuedEvent
}

func (e queuedEvent) valid() bool {
	return e.ChannelID != "" && (e.Kind == "role" || ((e.Kind == "join" || e.Kind == "leave") && e.UserID != ""))
}

// recordEvent queues a role change of the selector bot received over the WebSocket.
func (p *Feature) recordEvent(event *model.WebSocketEvent) error {
	if event.EventType() != model.WebsocketEventChannelMemberUpdated {
		return errors.New("unsupported notification-free event")
	}
	raw, ok := event.GetData()["channelMember"].(string)
	if !ok {
		return errors.New("invalid notification-free channel-member event")
	}
	var member model.ChannelMember
	if err := json.Unmarshal([]byte(raw), &member); err != nil {
		return fmt.Errorf("decode notification-free channel-member event: %w", err)
	}
	if member.UserId != p.botID {
		return nil
	}
	if member.ChannelId == "" {
		return errors.New("notification-free channel-member event has no channel")
	}
	return p.enqueue(queuedEvent{Kind: "role", ChannelID: member.ChannelId, Admin: member.SchemeAdmin})
}

// recordMembership queues a join or leave reported by a Mattermost plugin hook.
func (p *Feature) recordMembership(kind, channelID, userID string) error {
	initial, err := p.baselineInProgress()
	if err != nil {
		return err
	}
	return p.enqueue(queuedEvent{Kind: kind, ChannelID: channelID, UserID: userID, Initial: initial})
}

// baselineInProgress reports whether the first channel snapshot has not been
// completed. Members joining in that window may already be in the snapshot but
// still need their notification preferences updated.
func (p *Feature) baselineInProgress() (bool, error) {
	if p.baselined.Load() {
		return false, nil
	}
	data, appErr := p.api.KVGet(indexKey)
	if appErr != nil {
		return false, appErr
	}
	if data == nil {
		return true, nil
	}
	p.baselined.Store(true)
	return false, nil
}

func (p *Feature) enqueue(queued queuedEvent) error {
	data, err := json.Marshal(queued)
	if err != nil {
		return err
	}
	p.eventLock.Lock()
	defer p.eventLock.Unlock()
	now := time.Now().UnixNano()
	if now <= p.lastEvent {
		now = p.lastEvent + 1
	}
	p.lastEvent = now
	key := fmt.Sprintf("%s%020d_%s", eventPrefix, now, model.NewId())
	if appErr := p.api.KVSet(key, data); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Feature) pendingEvents() ([]eventRecord, error) {
	var keys []string
	for page := 0; ; page++ {
		batch, appErr := p.api.KVList(page, pageSize)
		if appErr != nil {
			return nil, appErr
		}
		for _, key := range batch {
			if strings.HasPrefix(key, eventPrefix) {
				keys = append(keys, key)
			}
		}
		if len(batch) < pageSize {
			break
		}
	}
	sort.Strings(keys)
	records := make([]eventRecord, 0, len(keys))
	for _, key := range keys {
		data, appErr := p.api.KVGet(key)
		if appErr != nil {
			return nil, appErr
		}
		if data == nil {
			continue
		}
		var event queuedEvent
		if err := json.Unmarshal(data, &event); err != nil || !event.valid() {
			p.reportError("Could not decode notification-free event", "error", fmt.Errorf("invalid event %q", key))
			if appErr := p.api.KVDelete(key); appErr != nil {
				return nil, appErr
			}
			continue
		}
		records = append(records, eventRecord{key: key, queuedEvent: event})
	}
	return records, nil
}

// processEvents handles all queued events, grouped by channel so each channel's
// state and bot membership are read once per batch rather than once per event.
func (p *Feature) processEvents() error {
	if !p.getConfiguration().Enabled {
		return nil
	}
	records, err := p.pendingEvents()
	if err != nil {
		return err
	}
	var order []string
	groups := make(map[string][]eventRecord)
	for _, record := range records {
		if _, ok := groups[record.ChannelID]; !ok {
			order = append(order, record.ChannelID)
		}
		groups[record.ChannelID] = append(groups[record.ChannelID], record)
	}
	for _, channelID := range order {
		if !p.getConfiguration().Enabled {
			return nil
		}
		if err := p.processChannelEvents(channelID, groups[channelID]); err != nil {
			p.reportError("Could not process notification-free events", "channel_id", channelID, "error", err)
		}
	}
	return nil
}

// discardEvents drops events queued before the feature was disabled.
func (p *Feature) discardEvents() {
	records, err := p.pendingEvents()
	if err == nil {
		err = p.deleteEvents(records)
	}
	if err != nil {
		p.reportError("Could not discard notification-free events", "error", err)
	}
}

func (p *Feature) deleteEvents(records []eventRecord) error {
	for _, record := range records {
		if appErr := p.api.KVDelete(record.key); appErr != nil {
			return appErr
		}
	}
	return nil
}

func (p *Feature) processChannelEvents(channelID string, records []eventRecord) error {
	channel, appErr := p.api.GetChannel(channelID)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return p.deleteEvents(records)
		}
		return appErr
	}
	if channel == nil {
		return errors.New("channel lookup returned no channel")
	}
	if channel.DeleteAt != 0 || (channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) ||
		(channel.Name == model.DefaultChannelName && !p.getConfiguration().IncludeTownSquare) {
		return p.deleteEvents(records)
	}
	botMember, appErr := p.api.GetChannelMember(channel.Id, p.botID)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return p.deleteEvents(records)
		}
		return appErr
	}
	if botMember == nil {
		return errors.New("bot membership lookup returned no member")
	}
	admin := botMember.SchemeAdmin
	// A role event that still matches the bot's current role needs a full
	// reconciliation, which also covers any membership events for the channel.
	for _, record := range records {
		if record.Kind == "role" && record.Admin == admin {
			if err := p.reconcileChannel(channel, false); err != nil {
				return err
			}
			return p.deleteEvents(records)
		}
	}
	state, err := p.loadState(channel.Id)
	if err != nil {
		return err
	}
	if state == nil && !admin {
		return p.deleteEvents(records)
	}
	if admin && (state == nil || !state.Admin) {
		if err := p.reconcileChannel(channel, false); err != nil {
			return err
		}
		return p.deleteEvents(records)
	}
	for start := 0; start < len(records); start += membershipChunkSize {
		end := min(start+membershipChunkSize, len(records))
		done, err := p.applyMembershipChunk(channel, state, admin, records[start:end])
		if err != nil || !done {
			return err
		}
	}
	return nil
}

// applyMembershipChunk applies joins and leaves to the in-memory snapshot,
// updates preferences of newly joined members, then persists the snapshot once
// and removes the chunk's events. It returns false when handling was paused by
// disabling the feature; the events then stay queued.
func (p *Feature) applyMembershipChunk(channel *model.Channel, state *channelState, admin bool, chunk []eventRecord) (bool, error) {
	touched := make(map[string]bool)
	for _, record := range chunk {
		switch record.Kind {
		case "leave":
			delete(state.Members, record.UserID)
			delete(state.Pending, record.UserID)
			delete(touched, record.UserID)
		case "join":
			if !admin || (state.Members[record.UserID] && !record.Initial) {
				continue
			}
			state.Members[record.UserID] = true
			state.Pending[record.UserID] = true
			touched[record.UserID] = true
		}
	}
	if len(touched) > 0 {
		botMember, appErr := p.api.GetChannelMember(channel.Id, p.botID)
		if appErr != nil {
			return false, appErr
		}
		// If the role changed meanwhile, updates stay pending for the
		// reconciliation triggered by the role transition.
		if botMember != nil && botMember.SchemeAdmin == admin {
			for userID := range touched {
				if !p.getConfiguration().Enabled {
					return false, nil
				}
				if err := p.notifyJoinedMember(channel, userID, admin); err != nil {
					p.reportError("Could not update channel notification preferences", "channel_id", channel.Id, "user_id", userID, "error", err)
					continue
				}
				delete(state.Pending, userID)
			}
		}
	}
	if err := p.saveState(channel.Id, state); err != nil {
		return false, err
	}
	return true, p.deleteEvents(chunk)
}

// notifyJoinedMember performs the minimal calls needed for a member that the
// membership hook reported as just joined.
func (p *Feature) notifyJoinedMember(channel *model.Channel, userID string, admin bool) error {
	config := p.getConfiguration()
	if !config.Enabled || (channel.Name == model.DefaultChannelName && !config.IncludeTownSquare) {
		return errors.New("notification-free channel handling disabled")
	}
	user, appErr := p.api.GetUser(userID)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return nil
		}
		return appErr
	}
	if user == nil {
		return errors.New("user lookup returned no user")
	}
	if user.IsBot {
		return nil
	}
	if _, appErr := p.api.UpdateChannelMemberNotifications(channel.Id, userID, notificationProps(admin)); appErr != nil {
		// A member who has left already is handled by the queued leave event.
		if appErr.StatusCode == http.StatusNotFound {
			return nil
		}
		return appErr
	}
	return nil
}

func notificationProps(admin bool) map[string]string {
	level := model.ChannelNotifyAll
	if admin {
		level = model.ChannelNotifyMention
	}
	return map[string]string{
		model.DesktopNotifyProp: level, model.PushNotifyProp: level,
		model.DesktopThreadsNotifyProp: model.ChannelNotifyAll, model.PushThreadsNotifyProp: model.ChannelNotifyAll,
	}
}
