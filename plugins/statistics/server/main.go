package main

import (
	"net/http"
	"sync"

	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi"
)

type Plugin struct {
	plugin.MattermostPlugin
	statsLock  sync.Mutex
	statsStore *pluginapi.Client
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/stats" && r.URL.Path != "/stats/channels" {
		http.NotFound(w, r)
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
