package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/botsettings"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/bot-settings/server/websitepublisher"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	ErrorChannelID               string
	WebsitePublisherBotID        string
	WebsitePublisherChannels     []websitepublisher.Channel
	WebsitePublisherCommittees   []websitepublisher.Committee
	WebsitePublisherGlobalUsers  []string
	WebsitePublisherGlobalGroups []string
}

func (c configuration) websitePublisherSettings() websitepublisher.Settings {
	return websitepublisher.Settings{
		Channels:     c.WebsitePublisherChannels,
		Committees:   c.WebsitePublisherCommittees,
		GlobalUsers:  c.WebsitePublisherGlobalUsers,
		GlobalGroups: c.WebsitePublisherGlobalGroups,
	}
}

type Plugin struct {
	plugin.MattermostPlugin
	updateMu  sync.Mutex
	mu        sync.RWMutex
	config    configuration
	configErr error
	// configState mirrors configErr for the dashboard status page.
	configState dashboard.ConfigState
	reporter    reporting.Reporter
}

func (p *Plugin) snapshot() (configuration, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.config, p.configErr
}

func (p *Plugin) OnConfigurationChange() error {
	return p.configState.Record(p.loadConfiguration())
}

func (p *Plugin) loadConfiguration() (result error) {
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	defer func() {
		if result != nil {
			p.mu.Lock()
			p.config = configuration{}
			p.configErr = result
			p.mu.Unlock()
		}
	}()
	var config configuration
	if err := p.API.LoadPluginConfiguration(&config); err != nil {
		return fmt.Errorf("load bot settings configuration: %w", err)
	}
	settings := config.websitePublisherSettings()
	if err := settings.Prepare(); err != nil {
		return fmt.Errorf("website-publisher settings: %w", err)
	}
	if config.ErrorChannelID != "" && !model.IsValidId(config.ErrorChannelID) {
		return fmt.Errorf("ErrorChannelID requires a valid channel ID")
	}
	if config.WebsitePublisherBotID != "" {
		if err := botsettings.ValidateBot(p.API, config.WebsitePublisherBotID); err != nil {
			return fmt.Errorf("WebsitePublisherBotID: %w", err)
		}
	}
	config.WebsitePublisherChannels = settings.Channels
	config.WebsitePublisherCommittees = settings.Committees
	config.WebsitePublisherGlobalUsers = settings.GlobalUsers
	config.WebsitePublisherGlobalGroups = settings.GlobalGroups
	p.mu.Lock()
	p.config = config
	p.configErr = nil
	p.mu.Unlock()
	return nil
}

func (p *Plugin) OnActivate() error {
	return nil
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	if dashboard.ServeStatus(w, r, p.API, p.dashboardStatus) {
		return
	}
	handler := botsettings.Handler{
		API: p.API,
		Routes: map[string]func() botsettings.Endpoint{
			"/bots/website-publisher/settings": func() botsettings.Endpoint {
				config, configErr := p.snapshot()
				return botsettings.Endpoint{
					BotID:       config.WebsitePublisherBotID,
					Unavailable: configErr,
					Settings: func(ctx context.Context) (any, error) {
						return config.websitePublisherSettings().Resolve(ctx, p.API)
					},
				}
			},
		},
		ReportError: func(err error) {
			config, _ := p.snapshot()
			fields := []any{"error", err}
			var groupErr *botsettings.GroupError
			if errors.As(err, &groupErr) {
				fields = append(fields, "group", groupErr.GroupID)
			}
			p.reporter.Error(p.API, config.WebsitePublisherBotID, config.ErrorChannelID, "Could not serve website-publisher settings", fields...)
		},
	}
	handler.ServeHTTP(w, r)
}

func (p *Plugin) dashboardStatus(context.Context) []dashboard.StatusItem {
	config, _ := p.snapshot()
	bot := dashboard.StatusItem{Label: "Website-publisher bot", Value: "Not configured", Level: dashboard.LevelInfo}
	if config.WebsitePublisherBotID != "" {
		bot.Value, bot.Level = "Configured", dashboard.LevelOK
	}
	count := func(label string, n int) dashboard.StatusItem {
		return dashboard.StatusItem{Label: label, Value: fmt.Sprintf("%d", n), Level: dashboard.LevelInfo}
	}
	return []dashboard.StatusItem{
		p.configState.StatusItem(),
		bot,
		count("Website-publisher channels", len(config.WebsitePublisherChannels)),
		count("Website-publisher committees", len(config.WebsitePublisherCommittees)),
		count("Global publisher users", len(config.WebsitePublisherGlobalUsers)),
		count("Global publisher groups", len(config.WebsitePublisherGlobalGroups)),
		dashboard.Channel("Error channel", config.ErrorChannelID),
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
