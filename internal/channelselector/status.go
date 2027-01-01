package channelselector

import (
	"encoding/json"
	"fmt"
	"sort"
)

// StatusChannelLimit bounds how many tracked channel states Status decodes.
const StatusChannelLimit = 200

// Summary is a cheap, read-only view of a selector's durable state.
type Summary struct {
	// Channels is the number of channels the selector bot belongs to.
	Channels int
	// Selected counts inspected channels where the selector bot is a channel admin.
	Selected int
	// PendingMembers counts inspected member updates awaiting a retry.
	PendingMembers int
	// QueuedChannels counts channels waiting for the next worker pass.
	QueuedChannels int
	// Inspected is the number of channel states decoded, at most StatusChannelLimit.
	Inspected int
}

// Status reads the channel index and up to StatusChannelLimit channel states
// without contacting Mattermost beyond the plugin KV store.
func (p *Feature) Status() (Summary, error) {
	p.dirtyLock.Lock()
	summary := Summary{QueuedChannels: len(p.dirtyChannels)}
	p.dirtyLock.Unlock()
	data, appErr := p.api.KVGet(p.definition.IndexKey)
	if appErr != nil {
		return summary, appErr
	}
	if data == nil {
		return summary, nil
	}
	known := make(map[string]bool)
	if err := json.Unmarshal(data, &known); err != nil {
		return summary, fmt.Errorf("decode channel index: %w", err)
	}
	channels := make([]string, 0, len(known))
	for channelID := range known {
		channels = append(channels, channelID)
	}
	sort.Strings(channels)
	summary.Channels = len(channels)
	for _, channelID := range channels[:min(len(channels), StatusChannelLimit)] {
		state, err := p.loadState(channelID)
		if err != nil {
			return summary, err
		}
		summary.Inspected++
		if state == nil {
			continue
		}
		if state.Admin {
			summary.Selected++
		}
		summary.PendingMembers += len(state.Pending)
	}
	return summary, nil
}
