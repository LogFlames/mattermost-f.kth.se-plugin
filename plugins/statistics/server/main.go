package main

import (
	"fmt"
	"net/http"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi"
)

type Plugin struct {
	plugin.MattermostPlugin
	statsLock  sync.Mutex
	statsStore *pluginapi.Client
	configLock sync.RWMutex
	config     configuration
	botID      string
	reporter   reporting.Reporter
}

type configuration struct {
	Enabled        bool
	ErrorChannelID string
}

func (p *Plugin) OnConfigurationChange() error {
	var config configuration
	if err := p.API.LoadPluginConfiguration(&config); err != nil {
		return fmt.Errorf("load statistics configuration: %w", err)
	}
	p.configLock.Lock()
	p.config = config
	p.configLock.Unlock()
	return nil
}

func (p *Plugin) getConfiguration() configuration {
	p.configLock.RLock()
	defer p.configLock.RUnlock()
	return p.config
}

func (p *Plugin) OnActivate() error {
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-statistics-bot", DisplayName: "f.kth.se-plugin",
		Description: "Reports statistics plugin errors.",
	})
	if err != nil {
		return err
	}
	p.botID = account.UserId
	return nil
}

func (p *Plugin) reportError(operation string, err error) {
	p.reporter.Error(p.API, p.botID, p.getConfiguration().ErrorChannelID, operation, "error", err.Error())
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/stats" && r.URL.Path != "/stats/channels" {
		http.NotFound(w, r)
		return
	}
	if !p.getConfiguration().Enabled {
		http.Error(w, "Statistics are disabled.", http.StatusServiceUnavailable)
		return
	}
	p.serveStats(w, r)
}

func (p *Plugin) OnDeactivate() error {
	p.statsLock.Lock()
	defer p.statsLock.Unlock()
	if p.statsStore != nil {
		return p.statsStore.Store.Close()
	}
	return nil
}

func main() {
	plugin.ClientMain(&Plugin{})
}
