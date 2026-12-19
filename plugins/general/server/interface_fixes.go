package main

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mattermost/mattermost/server/public/plugin"
)

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasPrefix(r.URL.Path, "/admin/") {
		p.serveAdminDashboard(w, r)
		return
	}
	if r.URL.Path != "/interface-fixes" && r.URL.Path != "/status" {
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
	response := map[string]bool{"team_leave_cleanup": config.TeamLeaveCleanupEnabled}
	if r.URL.Path == "/interface-fixes" {
		response = map[string]bool{
			"profile_popover_wrap": config.ProfilePopoverWrapEnabled,
			"admin_console_layout": config.AdminConsoleLayoutFixEnabled,
		}
	}
	if err := json.NewEncoder(w).Encode(response); err != nil {
		p.reportError("Could not send interface fix settings", "error", err)
	}
}
