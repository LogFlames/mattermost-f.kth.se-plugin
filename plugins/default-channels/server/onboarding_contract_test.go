package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/defaultchannels"
	"github.com/mattermost/mattermost/server/public/model"
)

func TestOnboardingContract(t *testing.T) {
	p, api := newDefaultChannelTestPlugin(t)
	userID, channelID := model.NewId(), model.NewId()
	api.channels[channelID] = model.Channel{Id: channelID, TeamId: model.NewId(), Type: model.ChannelTypeOpen, DefaultCategoryName: "Welcome"}
	api.members = model.ChannelMembers{{ChannelId: channelID, UserId: userID}}
	api.settings["defaultchannels_custom"] = []string{channelID}
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, caller, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if caller != "" {
			r.Header.Set("Mattermost-Plugin-ID", caller)
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		return w
	}
	for _, caller := range []string{"", "some-other-plugin"} {
		if got := request(http.MethodGet, defaultchannels.Defaults, caller, "").Code; got != http.StatusForbidden {
			t.Fatalf("caller %q got %d", caller, got)
		}
	}
	w := request(http.MethodGet, defaultchannels.Defaults, defaultchannels.KeycloakID, "")
	var defaults defaultchannels.DefaultChannels
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &defaults) != nil || defaults.Version != defaultchannels.Version || len(defaults.ChannelIDs) != 1 || defaults.ChannelIDs[0] != channelID {
		t.Fatalf("unexpected defaults: %d %s", w.Code, w.Body.String())
	}
	if got := request(http.MethodGet, defaultchannels.Defaults, defaultchannels.GeneralID, "").Code; got != http.StatusOK {
		t.Fatalf("message utilities defaults read got %d", got)
	}
	body := `{"user_id":"` + userID + `","channel_id":"` + channelID + `"}`
	if got := request(http.MethodPost, defaultchannels.Placement, defaultchannels.GeneralID, body).Code; got != http.StatusForbidden {
		t.Fatalf("message utilities placement got %d", got)
	}
	w = request(http.MethodPost, defaultchannels.Placement, defaultchannels.KeycloakID, body)
	if w.Code != http.StatusOK || len(api.kv) != 0 || len(p.categoryDirty) != 1 {
		t.Fatalf("placement was not coalesced: %d %s jobs=%d dirty=%d", w.Code, w.Body.String(), len(api.kv), len(p.categoryDirty))
	}
	p.flushCategoryDirtyJobs(context.Background())
	if len(api.kv) != 1 {
		t.Fatalf("coalesced placement was not persisted: jobs=%d", len(api.kv))
	}
	for _, data := range api.kv {
		var job categoryJob
		if err := json.Unmarshal(data, &job); err != nil || job.ChannelID != channelID || !job.FixedScope || len(job.Pending) != 1 {
			t.Fatalf("invalid category job: %s", data)
		}
		if _, ok := job.Pending[userID]; !ok {
			t.Fatalf("missing queued user: %s", data)
		}
	}
	api.failSave = true
	if got := request(http.MethodPost, defaultchannels.Placement, defaultchannels.KeycloakID, body).Code; got != http.StatusOK {
		t.Fatalf("coalesced placement request returned %d", got)
	}
	p.flushCategoryDirtyJobs(context.Background())
	if len(p.categoryDirty) != 1 {
		t.Fatal("failed persistence did not retain dirty work")
	}
	api.failSave = false
	api.members = nil
	if got := request(http.MethodPost, defaultchannels.Placement, defaultchannels.KeycloakID, body).Code; got != http.StatusConflict {
		t.Fatalf("non-member placement returned %d", got)
	}
	if got := request(http.MethodPost, defaultchannels.Placement, defaultchannels.KeycloakID, body+` {}`).Code; got != http.StatusBadRequest {
		t.Fatalf("trailing data returned %d", got)
	}
}
