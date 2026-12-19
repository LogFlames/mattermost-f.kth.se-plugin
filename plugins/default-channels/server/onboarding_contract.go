package main

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/defaultchannels"
	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Plugin) serveOnboardingContract(w http.ResponseWriter, r *http.Request) {
	caller := r.Header.Get("Mattermost-Plugin-ID")
	readsDefaults := r.URL.Path == defaultchannels.Defaults && r.Method == http.MethodGet && caller == defaultchannels.GeneralID
	if caller != defaultchannels.KeycloakID && !readsDefaults {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	config := p.getConfiguration()
	if r.URL.Path == defaultchannels.Placement && !config.CategoriesEnabled {
		http.Error(w, "The required team/channels feature is disabled", http.StatusServiceUnavailable)
		return
	}
	switch r.URL.Path {
	case defaultchannels.Defaults:
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ids := config.defaultChannelIDs()
		if ids == nil {
			ids = []string{}
		}
		_ = json.NewEncoder(w).Encode(defaultchannels.DefaultChannels{Version: defaultchannels.Version, ChannelIDs: ids, Enabled: config.DefaultChannels_OnOffBool})
	case defaultchannels.Placement:
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var input defaultchannels.CategoryPlacement
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || !model.IsValidId(input.UserID) || !model.IsValidId(input.ChannelID) {
			http.Error(w, "Invalid placement request", http.StatusBadRequest)
			return
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			http.Error(w, "Invalid placement request", http.StatusBadRequest)
			return
		}
		channel, appErr := p.API.GetChannel(input.ChannelID)
		if appErr != nil || channel == nil {
			p.reportError("Cannot load channel for onboarding category placement", "channel_id", input.ChannelID, "error", appErr)
			http.Error(w, "Could not load channel", http.StatusServiceUnavailable)
			return
		}
		member, appErr := p.API.GetChannelMember(input.ChannelID, input.UserID)
		if appErr != nil || member == nil {
			http.Error(w, "User is not a channel member or membership could not be verified", http.StatusConflict)
			return
		}
		if err := p.queueMemberDefaultCategory(input.UserID, channel, false); err != nil {
			p.reportError("Cannot queue onboarding category placement", "channel_id", input.ChannelID, "user_id", input.UserID, "error", err)
			http.Error(w, "Could not queue category placement", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(defaultchannels.Acknowledgement{Version: defaultchannels.Version})
	}
}
