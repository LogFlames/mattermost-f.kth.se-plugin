package main

import (
	"encoding/json"
	"net/http"

	"github.com/mattermost/mattermost/server/public/plugin"
)

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/interface-fixes" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Mattermost-User-Id") == "" {
		http.Error(w, "Sign in required", http.StatusUnauthorized)
		return
	}
	config := p.getConfiguration()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]bool{
		"profile_popover_wrap": config.ProfilePopoverWrapEnabled,
		"admin_console_layout": config.AdminConsoleLayoutFixEnabled,
	}); err != nil {
		p.reportError("Could not send interface fix settings", "error", err)
	}
}
