package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
)

const digestStatusTimeFormat = "2006-01-02 15:04 MST"

func (p *Plugin) dashboardStatus(context.Context) []dashboard.StatusItem {
	config, _ := p.snapshot()
	p.mu.RLock()
	apiKey := p.apiKey
	p.mu.RUnlock()
	items := []dashboard.StatusItem{p.configState.StatusItem(), dashboard.Feature("Dagblad", config.Enabled)}
	items = append(items, digestRequiredItem("Mistral API key", strings.TrimSpace(apiKey) != "", config.Enabled))
	model := dashboard.StatusItem{Label: "Mistral model", Value: strings.TrimSpace(config.Model.ID), Level: dashboard.LevelOK}
	if model.Value == "" {
		model = digestRequiredItem("Mistral model", false, config.Enabled)
	}
	items = append(items, model)
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		return append(items, dashboard.StatusItem{Label: "Schedule", Value: "Timezone unavailable", Level: dashboard.LevelError})
	}
	now := time.Now().In(location)
	for _, cadence := range []string{"daily", "weekly"} {
		items = append(items, p.digestCadenceStatus(config, cadence, now)...)
	}
	return append(items,
		dashboard.Channel("Error channel", config.ErrorChannelID),
		dashboard.Channel("Audit channel", config.AuditChannelID),
	)
}

func digestRequiredItem(label string, configured, required bool) dashboard.StatusItem {
	switch {
	case configured:
		return dashboard.StatusItem{Label: label, Value: "Configured", Level: dashboard.LevelOK}
	case required:
		return dashboard.StatusItem{Label: label, Value: "Not configured", Level: dashboard.LevelWarning}
	default:
		return dashboard.StatusItem{Label: label, Value: "Not configured", Level: dashboard.LevelInfo}
	}
}

// digestCadenceStatus reports a cadence's destinations, next slot and
// persisted pending or unfinished run without contacting Mistral.
func (p *Plugin) digestCadenceStatus(config configuration, cadence string, now time.Time) []dashboard.StatusItem {
	name := strings.ToUpper(cadence[:1]) + cadence[1:]
	destinations, _ := digestDestinations(config, cadence)
	if len(destinations) == 0 {
		return []dashboard.StatusItem{{Label: name + " digest", Value: "No destinations", Level: dashboard.LevelOff}}
	}
	items := []dashboard.StatusItem{{Label: name + " digest", Value: fmt.Sprintf("%d destination(s)", len(destinations)), Level: dashboard.LevelOK}}
	next := dashboard.StatusItem{Label: "Next " + cadence + " digest", Value: "Not scheduled", Level: dashboard.LevelOff}
	if config.Enabled {
		latest, err := latestDigestSlot(cadence, config.DailyTime, config.WeeklyDay, config.WeeklyTime, now, now.Location())
		if err != nil {
			next = dashboard.StatusItem{Label: next.Label, Value: "Invalid schedule", Level: dashboard.LevelError}
		} else {
			days := 1
			if cadence == "weekly" {
				days = 7
			}
			next = dashboard.StatusItem{Label: next.Label, Value: latest.AddDate(0, 0, days).Format(digestStatusTimeFormat), Level: dashboard.LevelInfo}
		}
	}
	items = append(items, next)
	state, err := p.readState(cadence)
	label := "Pending " + cadence + " run"
	if err != nil {
		return append(items, dashboard.StatusItem{Label: label, Value: "Unreadable state", Level: dashboard.LevelError})
	}
	switch {
	case state.Pending != nil:
		slot := time.UnixMilli(state.Pending.Slot).In(now.Location())
		published := 0
		for _, part := range state.Pending.Parts {
			if part.PostID != "" {
				published++
			}
		}
		item := dashboard.StatusItem{Label: label, Value: "Pending for " + slot.Format(digestStatusTimeFormat), Level: dashboard.LevelInfo,
			Detail: fmt.Sprintf("%d of %d post(s) published", published, len(state.Pending.Parts))}
		if timing, timingErr := parseDigestTiming(config); timingErr == nil && now.Sub(slot) > timing.Grace {
			item.Value, item.Level = "Blocked since "+slot.Format(digestStatusTimeFormat), dashboard.LevelWarning
		}
		items = append(items, item)
	case state.GenerationSlot > state.Slot && now.UnixMilli() > state.GenerationSlot:
		slot := time.UnixMilli(state.GenerationSlot).In(now.Location())
		items = append(items, dashboard.StatusItem{Label: label, Value: "Generation failed for " + slot.Format(digestStatusTimeFormat),
			Level: dashboard.LevelWarning, Detail: "The next scheduled slot will retry with the previous coverage."})
	default:
		items = append(items, dashboard.StatusItem{Label: label, Value: "None", Level: dashboard.LevelOK})
	}
	return items
}
