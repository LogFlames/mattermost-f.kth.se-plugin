package channelselector

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

// recordEvent marks a selector-bot role change for reconciliation.
func (p *Feature) recordEvent(event *model.WebSocketEvent) error {
	if event.EventType() != model.WebsocketEventChannelMemberUpdated {
		return errors.New("unsupported channel selector event")
	}
	raw, ok := event.GetData()["channelMember"].(string)
	if !ok {
		return errors.New("invalid channel selector member event")
	}
	var member model.ChannelMember
	if err := json.Unmarshal([]byte(raw), &member); err != nil {
		return fmt.Errorf("decode channel selector member event: %w", err)
	}
	if member.UserId != p.botID {
		return nil
	}
	if member.ChannelId == "" {
		return errors.New("channel selector member event has no channel")
	}
	p.markDirty(member.ChannelId)
	return nil
}

// recordMembership marks a channel whose membership snapshot may have changed.
func (p *Feature) recordMembership(_, channelID, _ string) error {
	if strings.TrimSpace(channelID) == "" {
		return errors.New("channel selector membership event has no channel")
	}
	p.markDirty(channelID)
	return nil
}

func (p *Feature) markDirty(channelID string) {
	p.dirtyLock.Lock()
	if p.dirtyChannels == nil {
		p.dirtyChannels = make(map[string]struct{})
	}
	p.dirtyChannels[channelID] = struct{}{}
	p.dirtyLock.Unlock()
}

func (p *Feature) takeDirtyChannels() []string {
	p.dirtyLock.Lock()
	channels := make([]string, 0, len(p.dirtyChannels))
	for channelID := range p.dirtyChannels {
		channels = append(channels, channelID)
	}
	p.dirtyChannels = make(map[string]struct{})
	p.dirtyLock.Unlock()
	sort.Strings(channels)
	return channels
}

// processEvents reconciles each dirty channel once, regardless of event count.
func (p *Feature) processEvents() error {
	if !p.getConfiguration().Enabled {
		return nil
	}
	var firstErr error
	for _, channelID := range p.takeDirtyChannels() {
		if !p.getConfiguration().Enabled {
			p.markDirty(channelID)
			continue
		}
		channel, appErr := p.api.GetChannel(channelID)
		if appErr != nil {
			if appErr.StatusCode == http.StatusNotFound {
				continue
			}
			p.markDirty(channelID)
			if firstErr == nil {
				firstErr = appErr
			}
			continue
		}
		if channel == nil {
			p.markDirty(channelID)
			if firstErr == nil {
				firstErr = errors.New("channel lookup returned no channel")
			}
			continue
		}
		if channel.DeleteAt != 0 || (channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) ||
			(channel.Name == model.DefaultChannelName && !p.getConfiguration().IncludeTownSquare) {
			continue
		}
		if err := p.reconcileChannel(channel, false); err != nil {
			p.markDirty(channelID)
			p.reportError("Could not reconcile "+p.definition.Name+" channel", "channel_id", channelID, "error", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// discardEvents drops in-memory dirty state while disabled. Re-enable and the
// periodic reconciliation recover the current channel memberships.
func (p *Feature) discardEvents() {
	p.dirtyLock.Lock()
	p.dirtyChannels = make(map[string]struct{})
	p.dirtyLock.Unlock()
}
