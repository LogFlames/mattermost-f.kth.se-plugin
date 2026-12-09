package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/threadlocking"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

// Add trusted plugin IDs here when a feature needs this contract.
var threadPluginAllowlist = []string{}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.URL.Path {
	case mentionReviewPath:
		p.serveMentionReview(w, r)
		return
	}
	if r.URL.Path != threadlocking.Path {
		http.NotFound(w, r)
		return
	}
	caller := r.Header.Get("Mattermost-Plugin-ID")
	if !model.IsValidPluginId(caller) || !slices.Contains(threadPluginAllowlist, caller) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	p.serveThreadContract(w, r, caller)
}

func (p *Plugin) serveThreadContract(w http.ResponseWriter, r *http.Request, caller string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !p.getConfiguration().ThreadLockingEnabled {
		http.Error(w, "Thread locking is disabled", http.StatusServiceUnavailable)
		return
	}
	var input threadlocking.Request
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Version != threadlocking.Version || input.Locked == nil || !model.IsValidId(input.PostID) {
		http.Error(w, "Invalid thread locking request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		http.Error(w, "Invalid thread locking request", http.StatusBadRequest)
		return
	}
	root, err := p.threadRoot(input.PostID)
	if err != nil {
		p.reportError("Could not resolve inter-plugin thread target", "post_id", input.PostID, "plugin_id", caller, "error", err)
		http.Error(w, "Could not resolve thread", http.StatusServiceUnavailable)
		return
	}
	changed, err := p.setThreadLocked(root, *input.Locked)
	if err != nil {
		p.reportError("Could not change inter-plugin thread locking", "root_id", root.Id, "channel_id", root.ChannelId, "plugin_id", caller, "error", err)
		http.Error(w, "Thread change failed; outcome may be partial or unknown", http.StatusServiceUnavailable)
		return
	}
	if changed {
		p.audit(fmt.Sprintf("Plugin `%s` set thread locking to %t on root `%s` in channel `%s`.", caller, *input.Locked, root.Id, root.ChannelId))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(threadlocking.Response{Version: threadlocking.Version, RootID: root.Id, Changed: changed})
}
