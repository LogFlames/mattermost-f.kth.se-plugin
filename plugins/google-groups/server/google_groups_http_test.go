package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

type googleSyncConsoleTestAPI struct {
	*googleGroupSyncTestAPI
	teams    map[string]*model.Team
	failList bool
}

func TestGoogleSyncConsoleStop(t *testing.T) {
	api := &googleSyncConsoleTestAPI{googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
		categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}},
		systemAdmins:    map[string]bool{"system": true},
	}}
	p := &Plugin{configuration: &configuration{Enabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true}}
	p.SetAPI(api)
	request := func(user, method string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/google-groups/syncs/stop", bytes.NewReader(body))
		r.Header.Set("Mattermost-User-Id", user)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		return w
	}
	for _, tc := range []struct {
		user, method string
		status       int
	}{
		{"", http.MethodPost, http.StatusUnauthorized},
		{"other", http.MethodPost, http.StatusForbidden},
		{"system", http.MethodGet, http.StatusMethodNotAllowed},
		{"system", http.MethodPost, http.StatusBadRequest},
	} {
		if w := request(tc.user, tc.method, nil); w.Code != tc.status {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body)
		}
	}
	for _, channelID := range []string{"", "channel"} {
		job := googleGroupSync{TeamID: "team", ChannelID: channelID, GroupEmail: "group@example.org"}
		data, _ := json.Marshal(job)
		key := googleGroupSyncKey(job.TeamID, channelID, job.GroupEmail)
		api.kv[key] = data
		body, _ := json.Marshal(map[string]string{"team_id": job.TeamID, "channel_id": channelID, "group_email": job.GroupEmail, "record_hash": googleGroupRecordHash(data)})
		api.kv[key] = append(data, ' ')
		if w := request("system", http.MethodPost, body); w.Code != http.StatusConflict || len(api.kv[key]) == 0 {
			t.Fatalf("stale sync: %d %s", w.Code, w.Body)
		}
		api.kv[key] = data
		if w := request("system", http.MethodPost, body); w.Code != http.StatusOK || len(api.kv[key]) != 0 {
			t.Fatalf("stop %q: %d %s", channelID, w.Code, w.Body)
		}
	}
}

func TestGoogleUsergroupSyncConsoleAuthorizationAndErrors(t *testing.T) {
	api := &googleSyncConsoleTestAPI{googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
		categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}},
		systemAdmins:    map[string]bool{"system": true},
	}}
	p := &Plugin{configuration: &configuration{Enabled: true, GroupManagementEnabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true, GoogleGroupsUsergroupSyncs: []googleUsergroupSync{{Usergroup: "invalid"}}}}
	p.SetAPI(api)
	for _, tc := range []struct {
		user, method string
		status       int
	}{
		{"", http.MethodPost, http.StatusUnauthorized},
		{"other", http.MethodPost, http.StatusForbidden},
		{"system", http.MethodGet, http.StatusMethodNotAllowed},
		{"system", http.MethodPost, http.StatusInternalServerError},
	} {
		r := httptest.NewRequest(tc.method, "/google-groups/usergroup-syncs/run", nil)
		r.Header.Set("Mattermost-User-Id", tc.user)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		if w.Code != tc.status {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body)
		}
	}
}

func (a *googleSyncConsoleTestAPI) GetTeam(id string) (*model.Team, *model.AppError) {
	if team := a.teams[id]; team != nil {
		return team, nil
	}
	return nil, testAppError(http.StatusNotFound)
}

func (a *googleSyncConsoleTestAPI) KVList(page, perPage int) ([]string, *model.AppError) {
	if a.failList {
		return nil, testAppError(http.StatusInternalServerError)
	}
	return a.categoryTestAPI.KVList(page, perPage)
}

func googleSyncConsoleRequest(p *Plugin, method, user string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/google-groups/syncs", nil)
	r.Header.Set("Mattermost-User-Id", user)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	return w
}

func TestGoogleSyncConsoleAuthorization(t *testing.T) {
	api := &googleSyncConsoleTestAPI{googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
		categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}},
		systemAdmins:    map[string]bool{"system": true},
	}}
	p := &Plugin{configuration: &configuration{Enabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true}}
	p.SetAPI(api)
	for _, tc := range []struct {
		method, user string
		status       int
	}{
		{http.MethodGet, "", http.StatusUnauthorized},
		{http.MethodGet, "admin", http.StatusForbidden},
		{http.MethodPost, "system", http.StatusMethodNotAllowed},
		{http.MethodGet, "system", http.StatusOK},
	} {
		w := googleSyncConsoleRequest(p, tc.method, tc.user)
		if w.Code != tc.status {
			t.Errorf("%s %q: status %d, body %s", tc.method, tc.user, w.Code, w.Body)
		}
		if tc.status == http.StatusOK && !strings.Contains(w.Body.String(), `"syncs":[]`) {
			t.Errorf("empty list should be an array: %s", w.Body)
		}
	}
}

func TestGoogleSyncConsoleReportsStoredSyncs(t *testing.T) {
	lastSyncedAt := time.Now().Add(-time.Hour).UnixMilli()
	job := googleGroupSync{
		GroupEmail: "group@example.org", GroupName: "Example group", TeamID: "team", ChannelID: "channel",
		CreatedBy: "creator", ActingEmail: "actor@example.org", DeadlineAt: lastSyncedAt + 2*googleGroupSyncEvery.Milliseconds(), LastSyncedAt: lastSyncedAt,
	}
	missing := googleGroupSync{GroupEmail: "missing@example.org", TeamID: "missing-team", ChannelID: "missing-channel", CreatedBy: "missing-user"}
	data, _ := json.Marshal(job)
	missingData, _ := json.Marshal(missing)
	base := &categoryTestAPI{
		kv: map[string][]byte{
			googleGroupSyncKey(job.TeamID, job.ChannelID, job.GroupEmail):             data,
			googleGroupSyncKey(missing.TeamID, missing.ChannelID, missing.GroupEmail): missingData,
			googleGroupConfirmationPrefix + "other":                                   []byte("not a sync"),
		},
		channel: model.Channel{Id: "channel", Name: "general", DisplayName: "General", TeamId: "team", DeleteAt: 1},
	}
	api := &googleSyncConsoleTestAPI{
		googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
			categoryTestAPI: base, systemAdmins: map[string]bool{"system": true},
			usersByID: map[string]*model.User{"creator": {Id: "creator", Username: "alice"}},
		},
		teams: map[string]*model.Team{"team": {Id: "team", DisplayName: "Physics"}},
	}
	p := &Plugin{configuration: &configuration{Enabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true}}
	p.SetAPI(api)
	w := googleSyncConsoleRequest(p, http.MethodGet, "system")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var result googleGroupSyncOverview
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Syncs) != 2 {
		t.Fatalf("expected both stored syncs, including expired: %+v", result.Syncs)
	}
	if result.Cycle != "Sync cycle: 1 hour (hourly schedule)." {
		t.Fatalf("unexpected hourly cycle: %q", result.Cycle)
	}
	for _, entry := range result.Syncs {
		switch entry.GroupEmail {
		case job.GroupEmail:
			if entry.googleGroupSync != job || entry.TeamName != "Physics" || entry.ChannelName != "general" ||
				entry.ChannelDisplay != "General" || !entry.ChannelDeleted || entry.CreatorName != "alice" ||
				entry.NextSyncAt != googleGroupNextSyncAt(job, time.Now()) {
				t.Fatalf("incorrect sync details: %+v", entry)
			}
		case missing.GroupEmail:
			if entry.TeamID != missing.TeamID || entry.ChannelID != missing.ChannelID || entry.CreatedBy != missing.CreatedBy ||
				entry.TeamName != "" || entry.ChannelName != "" || entry.CreatorName != "" {
				t.Fatalf("missing references not preserved: %+v", entry)
			}
		default:
			t.Fatalf("unexpected sync: %+v", entry)
		}
	}
	p.setConfiguration(&configuration{Enabled: true, GroupManagementEnabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true, GoogleGroupsSyncMode: "continuous", GoogleGroupsSyncDelaySeconds: 10})
	w = googleSyncConsoleRequest(p, http.MethodGet, "system")
	if w.Code != http.StatusOK {
		t.Fatalf("continuous overview status %d: %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Cycle, "10 seconds") {
		t.Fatalf("continuous overview cycle: %q", result.Cycle)
	}
	overview, err := p.googleGroupSyncsForConsole()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(overview.Cycle, "10 seconds") {
		t.Fatalf("cycle should exclude expired records: %q", overview.Cycle)
	}
	for _, entry := range overview.Syncs {
		if entry.SyncMode != "continuous" || entry.NextSyncAt != 0 {
			t.Fatalf("continuous sync reported an hourly next run: %+v", entry)
		}
	}
	api.failList = true
	if w = googleSyncConsoleRequest(p, http.MethodGet, "system"); w.Code != http.StatusInternalServerError {
		t.Fatalf("list failure not reported: %d %s", w.Code, w.Body)
	}
	api.failList = false
	base.failChannel = "channel"
	if w = googleSyncConsoleRequest(p, http.MethodGet, "system"); w.Code != http.StatusInternalServerError {
		t.Fatalf("channel lookup failure not reported: %d %s", w.Code, w.Body)
	}
	base.failChannel = ""
	base.kv[googleGroupSyncPrefix+"bad"] = []byte("{")
	if w = googleSyncConsoleRequest(p, http.MethodGet, "system"); w.Code != http.StatusInternalServerError {
		t.Fatalf("malformed record not reported: %d %s", w.Code, w.Body)
	}
}
