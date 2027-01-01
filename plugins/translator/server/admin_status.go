package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
)

// dashboardStatus reports translator settings; translations run synchronously
// in hooks, so there is no durable queued work to count.
func (p *Plugin) dashboardStatus(context.Context) []dashboard.StatusItem {
	config := p.getConfiguration()
	p.configurationLock.RLock()
	apiKey := p.modelAPIKey
	p.configurationLock.RUnlock()
	enabled := config.TranslatorBot_OnOffBool
	credential := func(label string, configured bool) dashboard.StatusItem {
		switch {
		case configured:
			return dashboard.StatusItem{Label: label, Value: "Configured", Level: dashboard.LevelOK}
		case enabled:
			return dashboard.StatusItem{Label: label, Value: "Not configured", Level: dashboard.LevelWarning}
		default:
			return dashboard.StatusItem{Label: label, Value: "Not configured", Level: dashboard.LevelInfo}
		}
	}
	model := credential("Mistral model", false)
	if id := strings.TrimSpace(config.TranslatorBot_MistralModel.ID); id != "" {
		model = dashboard.StatusItem{Label: "Mistral model", Value: id, Level: dashboard.LevelOK}
	}
	channels := 0
	for _, entry := range config.TranslatorBot_Custom_ChannelList {
		channels += len(entry.ChannelIDs)
	}
	return []dashboard.StatusItem{
		p.configState.StatusItem(),
		dashboard.Feature("Translator", enabled),
		credential("Mistral API key", strings.TrimSpace(apiKey) != ""),
		model,
		{Label: "Automatic translation channels", Value: fmt.Sprintf("%d", channels), Level: dashboard.LevelInfo,
			Detail: fmt.Sprintf("%d configured group(s)", len(config.TranslatorBot_Custom_ChannelList))},
		{Label: "Excluded channels", Value: fmt.Sprintf("%d", len(config.TranslatorBot_Custom_ExcludedChannels)), Level: dashboard.LevelInfo},
		dashboard.Channel("Error channel", config.TranslatorBot_ErrorChannelID),
		dashboard.Channel("Audit channel", config.TranslatorBot_AuditChannelID),
	}
}
