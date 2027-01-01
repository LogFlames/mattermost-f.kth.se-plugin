package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/channelselector"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
)

func (p *Plugin) dashboardStatus(context.Context) []dashboard.StatusItem {
	p.mu.RLock()
	config, notificationFree, mutedChannel := p.config, p.notificationFree, p.mutedChannel
	p.mu.RUnlock()
	items := []dashboard.StatusItem{p.configState.StatusItem()}
	items = append(items, dashboard.Feature("Notification-free channels", config.NotificationFreeEnabled))
	items = append(items, selectorStatus("Notification-free", notificationFree)...)
	items = append(items, dashboard.Feature("Muted channels", config.MutedChannelEnabled))
	items = append(items, selectorStatus("Muted", mutedChannel)...)
	return append(items,
		dashboard.Feature("New-user notification defaults", config.NewUserNotificationsEnabled),
		dashboard.Channel("Error channel", config.ErrorChannelID),
		dashboard.Channel("Audit channel", config.AuditChannelID),
	)
}

// selectorStatus reports a channel selector's selected channels and queued work.
func selectorStatus(name string, feature *channelselector.Feature) []dashboard.StatusItem {
	if feature == nil {
		return []dashboard.StatusItem{{Label: name + " selector", Value: "Not running", Level: dashboard.LevelWarning}}
	}
	summary, err := feature.Status()
	if err != nil {
		return []dashboard.StatusItem{{Label: name + " selector", Value: "State unavailable", Level: dashboard.LevelError}}
	}
	selected := dashboard.StatusItem{Label: name + " channels selected", Value: fmt.Sprintf("%d", summary.Selected), Level: dashboard.LevelInfo,
		Detail: fmt.Sprintf("Selector bot is in %d channel(s)", summary.Channels)}
	pending := dashboard.StatusItem{Label: name + " queued updates", Value: fmt.Sprintf("%d member update(s)", summary.PendingMembers), Level: dashboard.LevelOK}
	if summary.QueuedChannels > 0 {
		pending.Detail = fmt.Sprintf("%d channel(s) waiting for the next pass", summary.QueuedChannels)
	}
	if summary.PendingMembers > 0 {
		pending.Level = dashboard.LevelWarning
	}
	if summary.Inspected < summary.Channels {
		selected.Detail += fmt.Sprintf("; first %d inspected", summary.Inspected)
		pending.Detail = strings.TrimPrefix(pending.Detail+fmt.Sprintf("; first %d channel(s) inspected", summary.Inspected), "; ")
	}
	return []dashboard.StatusItem{selected, pending}
}
