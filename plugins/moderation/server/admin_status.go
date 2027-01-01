package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/kvutil"
)

// statusUnfollowJobReads bounds how many queued unfollow jobs the status page decodes.
const statusUnfollowJobReads = 100

func (p *Plugin) dashboardStatus(context.Context) []dashboard.StatusItem {
	config := p.getConfiguration()
	items := []dashboard.StatusItem{
		p.configState.StatusItem(),
		dashboard.Feature("Thread locking", config.ThreadLockingEnabled),
	}
	if config.ThreadLockingEnabled {
		items = append(items, moderationBotItem("Thread-locked bot", p.getThreadBotID() != ""))
	}
	items = append(items,
		dashboard.Feature("At-channel command", config.AtChannel_OnOffBool),
		dashboard.Feature("Mention limits", config.MentionLimits_OnOffBool),
	)
	autoUnfollow := config.MentionLimits_OnOffBool && config.limits.anyAutoUnfollow()
	items = append(items, dashboard.Feature("Automatic unfollow", autoUnfollow))
	if autoUnfollow {
		items = append(items, moderationBotItem("Unfollow bot", p.unfollowBotID() != ""))
	}
	return append(items,
		p.unfollowJobStatus(),
		dashboard.Channel("Error channel", config.ErrorChannelID),
		dashboard.Channel("Audit channel", config.AuditChannelID),
	)
}

func moderationBotItem(label string, ready bool) dashboard.StatusItem {
	if ready {
		return dashboard.StatusItem{Label: label, Value: "Ready", Level: dashboard.LevelOK}
	}
	return dashboard.StatusItem{Label: label, Value: "Not set up", Level: dashboard.LevelWarning, Detail: "Check the error channel and server log."}
}

func (p *Plugin) unfollowJobStatus() dashboard.StatusItem {
	item := dashboard.StatusItem{Label: "Queued unfollow jobs"}
	keys, err := kvutil.ListKeys(p.API, unfollowJobPrefix, unfollowPageSize)
	if err != nil {
		item.Value, item.Level = "Unavailable", dashboard.LevelError
		return item
	}
	item.Value, item.Level = fmt.Sprintf("%d", len(keys)), dashboard.LevelInfo
	if len(keys) == 0 {
		item.Level = dashboard.LevelOK
		return item
	}
	retrying := 0
	for _, key := range keys[:min(len(keys), statusUnfollowJobReads)] {
		data, appErr := p.API.KVGet(key)
		if appErr != nil || len(data) == 0 {
			continue
		}
		var job unfollowJob
		if json.Unmarshal(data, &job) == nil && job.Attempts > 0 {
			retrying++
		}
	}
	if retrying > 0 {
		item.Level = dashboard.LevelWarning
		item.Detail = fmt.Sprintf("%d retrying after failures", retrying)
		if len(keys) > statusUnfollowJobReads {
			item.Detail += fmt.Sprintf(" among the first %d", statusUnfollowJobReads)
		}
	}
	return item
}
