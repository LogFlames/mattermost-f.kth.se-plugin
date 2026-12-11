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

const eventPrefix = "notification_free_event_"

type queuedEvent struct {
	Kind      string `json:"kind"`
	ChannelID string `json:"channel_id"`
	UserID    string `json:"user_id,omitempty"`
	Initial   bool   `json:"initial,omitempty"`
	Admin     bool   `json:"admin,omitempty"`
}

func (p *Feature) recordEvent(event *model.WebSocketEvent, initial bool) error {
	var queued queuedEvent
	switch event.EventType() {
	case model.WebsocketEventUserAdded, model.WebsocketEventUserRemoved:
		broadcast := event.GetBroadcast()
		userID, ok := event.GetData()["user_id"].(string)
		if !ok && event.EventType() == model.WebsocketEventUserRemoved && broadcast != nil &&
			broadcast.UserId == p.botID {
			return nil
		}
		if !ok || userID == "" || broadcast == nil || broadcast.ChannelId == "" {
			return errors.New("invalid notification-free membership event")
		}
		if userID == p.botID {
			return nil
		}
		kind := "join"
		if event.EventType() == model.WebsocketEventUserRemoved {
			kind = "leave"
		}
		queued = queuedEvent{Kind: kind, ChannelID: broadcast.ChannelId, UserID: userID, Initial: initial}
	case model.WebsocketEventChannelMemberUpdated:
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
		queued = queuedEvent{Kind: "role", ChannelID: member.ChannelId, Admin: member.SchemeAdmin}
	default:
		return errors.New("unsupported notification-free event")
	}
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

func (p *Feature) processEvents() error {
	var keys []string
	for page := 0; ; page++ {
		batch, appErr := p.api.KVList(page, pageSize)
		if appErr != nil {
			return appErr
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
	for _, key := range keys {
		if !p.getConfiguration().Enabled {
			return nil
		}
		data, appErr := p.api.KVGet(key)
		if appErr != nil {
			return appErr
		}
		if data == nil {
			continue
		}
		var event queuedEvent
		if err := json.Unmarshal(data, &event); err != nil || event.ChannelID == "" ||
			(event.Kind != "role" && event.Kind != "join" && event.Kind != "leave") ||
			(event.Kind != "role" && event.UserID == "") {
			p.reportError("Could not decode notification-free event", "error", fmt.Errorf("invalid event %q", key))
			continue
		}
		if err := p.processEvent(event); err != nil {
			p.reportError("Could not process notification-free event", "channel_id", event.ChannelID, "user_id", event.UserID, "error", err)
			continue
		}
		if appErr := p.api.KVDelete(key); appErr != nil {
			return appErr
		}
	}
	return nil
}

func (p *Feature) processEvent(event queuedEvent) error {
	channel, appErr := p.api.GetChannel(event.ChannelID)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return nil
		}
		return appErr
	}
	if channel == nil {
		return errors.New("channel lookup returned no channel")
	}
	if channel.DeleteAt != 0 || (channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) ||
		(channel.Name == model.DefaultChannelName && !p.getConfiguration().IncludeTownSquare) {
		return nil
	}
	botMember, appErr := p.api.GetChannelMember(channel.Id, p.botID)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return nil
		}
		return appErr
	}
	if botMember == nil {
		return errors.New("bot membership lookup returned no member")
	}
	if event.Kind == "role" {
		if botMember.SchemeAdmin != event.Admin {
			return nil
		}
		return p.reconcileChannel(channel, false)
	}
	if event.Kind == "leave" {
		state, err := p.loadState(channel.Id)
		if err != nil || state == nil {
			return err
		}
		delete(state.Members, event.UserID)
		delete(state.Pending, event.UserID)
		return p.saveState(channel.Id, state)
	}
	if !botMember.SchemeAdmin {
		return nil
	}
	state, err := p.loadState(channel.Id)
	if err != nil {
		return err
	}
	if state == nil || !state.Admin {
		return p.reconcileChannel(channel, false)
	}
	if state.Members[event.UserID] && !event.Initial {
		return nil
	}
	state.Members[event.UserID] = true
	state.Pending[event.UserID] = true
	if err := p.saveState(channel.Id, state); err != nil {
		return err
	}
	return p.reconcileChannel(channel, false)
}
