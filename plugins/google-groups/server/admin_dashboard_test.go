package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/scheduledmembership"
	"github.com/mattermost/mattermost/server/public/model"
)

func (a *categoryTestAPI) LogInfo(string, ...any) {}
func (a *categoryTestAPI) LogWarn(string, ...any) {}

// dashboardRequest sends a dashboard request as userID and decodes the response.
func dashboardRequest(t *testing.T, p *Plugin, userID, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, path, reader)
	request.Header.Set("Mattermost-User-Id", userID)
	recorder := httptest.NewRecorder()
	p.ServeHTTP(nil, recorder, request)
	var result map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("%s %s: decode %q: %v", method, path, recorder.Body.String(), err)
	}
	return recorder.Code, result
}

// dashboardPreviewAndApply previews input and applies the preview.
func dashboardPreviewAndApply(t *testing.T, p *Plugin, userID string, input map[string]any) (dashboard.Preview, map[string]any) {
	t.Helper()
	status, body := dashboardRequest(t, p, userID, http.MethodPost, "/admin/preview", input)
	if status != http.StatusOK {
		t.Fatalf("preview status %d: %v", status, body)
	}
	data, _ := json.Marshal(body)
	var preview dashboard.Preview
	if err := json.Unmarshal(data, &preview); err != nil {
		t.Fatal(err)
	}
	status, result := dashboardRequest(t, p, userID, http.MethodPost, "/admin/execute", map[string]any{"preview_id": preview.ID})
	if status != http.StatusOK {
		t.Fatalf("execute status %d: %v", status, result)
	}
	return preview, result
}

func changeUsers(preview dashboard.Preview) []string {
	var users []string
	for _, change := range preview.Changes {
		users = append(users, change.Kind+":"+change.Username)
	}
	return users
}

func TestDashboardTeamRemovalSchedulesJob(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	input := map[string]any{"action": teamRemovalDashboardAction, "team_id": "team", "params": map[string]string{
		"targets": "@all", "except": "u:kept,mm_createat_after:2026-08-01", "dm": "true", "contact": "@helper",
	}}
	preview, result := dashboardPreviewAndApply(t, p, "admin", input)
	if got := changeUsers(preview); !slices.Equal(got, []string{"remove from team:official"}) {
		t.Fatalf("changes = %v", got)
	}
	if result["queued"] != float64(1) || result["completed"] != float64(0) || result["failed"] != float64(0) {
		t.Fatalf("result = %v", result)
	}
	if len(api.teamRemoved) != 0 {
		t.Fatal("apply should queue the removal for the worker")
	}
	jobs, err := p.scheduledMembershipJobs()
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	job := jobs[0]
	if job.TargetID != "team" || job.CreatedBy != "admin" || job.Selector != scheduledmembership.SelectorAll ||
		job.Date != "" || !job.DM || job.ContactUserID != "helper" || len(job.Exemptions) != 2 {
		t.Fatalf("job = %+v", job)
	}
	p.runTeamRemovals(t.Context(), stockholmLocation(t), map[string]string{})
	if !slices.Equal(api.teamRemoved, []string{"official"}) {
		t.Fatalf("removed = %v", api.teamRemoved)
	}

	input["params"] = map[string]string{"targets": "@official,@missing-user-x"}
	if status, body := dashboardRequest(t, p, "admin", http.MethodPost, "/admin/preview", input); status != http.StatusBadRequest {
		t.Fatalf("unknown username accepted: %d %v", status, body)
	}
	input["params"] = map[string]string{"targets": "@student", "at": "2030-01-01"}
	preview, result = dashboardPreviewAndApply(t, p, "admin", input)
	if got := changeUsers(preview); !slices.Equal(got, []string{"remove from team:student"}) || result["queued"] != float64(1) {
		t.Fatalf("dated removal: changes=%v result=%v", got, result)
	}
	if jobs, _ := p.scheduledMembershipJobs(); len(jobs) != 1 || jobs[0].Date != "2030-01-01" || jobs[0].Selector != scheduledmembership.SelectorUsers {
		t.Fatalf("dated job = %+v", jobs)
	}
}

func TestDashboardTeamRemovalValidation(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	for name, params := range map[string]map[string]string{
		"missing targets":              {},
		"contact without dm":           {"targets": "@all", "contact": "@helper"},
		"invalid dm":                   {"targets": "@all", "dm": "yes"},
		"past date":                    {"targets": "@all", "at": "2020-01-01"},
		"invalid date":                 {"targets": "@all", "at": "2030-02-30"},
		"allow_missing without except": {"targets": "@all", "allow_missing": "year-28"},
		"unknown exemption":            {"targets": "@all", "except": "x:value"},
	} {
		input := map[string]any{"action": teamRemovalDashboardAction, "team_id": "team", "params": params}
		if status, body := dashboardRequest(t, p, "admin", http.MethodPost, "/admin/preview", input); status != http.StatusBadRequest {
			t.Errorf("%s: status %d, %v", name, status, body)
		}
	}
	input := map[string]any{"action": teamRemovalDashboardAction, "team_id": "team", "params": map[string]string{"targets": "@all"}}
	if status, _ := dashboardRequest(t, p, "official", http.MethodPost, "/admin/preview", input); status != http.StatusForbidden {
		t.Fatalf("non-admin status %d", status)
	}
	delete(api.teamPermissions, "admin")
	if status, _ := dashboardRequest(t, p, "admin", http.MethodPost, "/admin/preview", input); status != http.StatusBadRequest {
		t.Fatalf("missing team permission status %d", status)
	}
	p.configuration.ChannelSyncEnabled = false
	if status, body := dashboardRequest(t, p, "admin", http.MethodGet, "/admin/capabilities", nil); status != http.StatusOK || len(body["actions"].([]any)) != 0 {
		t.Fatalf("disabled capabilities: %d %v", status, body)
	}
	if jobs, _ := p.scheduledMembershipJobs(); len(jobs) != 0 || len(api.teamRemoved) != 0 {
		t.Fatal("rejected requests changed state")
	}
}

func newDashboardGroupAddPlugin(t *testing.T) (*Plugin, *googleGroupSyncTestAPI) {
	t.Helper()
	members := `[{"email":"requester@fysiksektionen.se","type":"USER"},{"email":"indirect@fysiksektionen.se","type":"USER"},` +
		`{"email":"outsider@fysiksektionen.se","type":"USER"},{"email":"nobody@fysiksektionen.se","type":"USER"},{"email":"nested@fysiksektionen.se","type":"GROUP"}]`
	key := setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		if request.URL.Host == "oauth2.googleapis.com" {
			return http.StatusOK, `{"access_token":"token"}`
		}
		if request.Method != http.MethodGet {
			t.Errorf("unexpected Google write request: %s %s", request.Method, request.URL)
			return http.StatusForbidden, `{}`
		}
		switch request.URL.Path {
		case "/admin/directory/v1/groups/team@fysiksektionen.se":
			return http.StatusOK, `{"id":"group-id","email":"team@fysiksektionen.se","name":"Team"}`
		case "/admin/directory/v1/groups/group-id/members":
			return http.StatusOK, `{"members":` + members + `}`
		}
		t.Errorf("unexpected Google request: %s", request.URL)
		return http.StatusNotFound, `{}`
	})
	api := &googleGroupSyncTestAPI{
		categoryTestAPI: &categoryTestAPI{
			kv: map[string][]byte{}, user: &model.User{Id: "requester", Email: "requester@fysiksektionen.se"},
			channel: model.Channel{Id: "channel", Name: "target", DisplayName: "Target", TeamId: "team", Type: model.ChannelTypeOpen},
		},
		users: map[string]*model.User{
			"requester@fysiksektionen.se": {Id: "requester", Username: "requester"},
			"indirect@fysiksektionen.se":  {Id: "indirect", Username: "indirect"},
			"outsider@fysiksektionen.se":  {Id: "outsider", Username: "outsider"},
			"nested@fysiksektionen.se":    {Id: "nested", Username: "nested"},
		},
		teamMembers: map[string]*model.TeamMember{
			"requester": {UserId: "requester", TeamId: "team"},
			"indirect":  {UserId: "indirect", TeamId: "team"},
		},
		channelMembers:  map[string]*model.ChannelMember{"requester": {ChannelId: "channel", UserId: "requester"}},
		systemAdmins:    map[string]bool{"requester": true},
		teamPermissions: map[string]map[*model.Permission]bool{"requester": {model.PermissionAddUserToTeam: true}},
	}
	p := &Plugin{pluginBot: model.Bot{UserId: "bot"}, configuration: &configuration{ChannelSyncEnabled: true,
		GoogleGroupsSyncDomain: "fysiksektionen.se", GoogleGroupsSyncServiceAccountKey: key,
		GoogleGroupChannelTeamAdminThreshold: 30, GoogleGroupChannelSystemAdminThreshold: 100,
	}}
	p.SetAPI(api)
	return p, api
}

func TestDashboardGroupAddToChannel(t *testing.T) {
	p, api := newDashboardGroupAddPlugin(t)
	input := map[string]any{"action": groupAddDashboardAction, "team_id": "team", "channel_id": "channel",
		"params": map[string]string{"target": "channel", "group": "team"}}
	preview, result := dashboardPreviewAndApply(t, p, "requester", input)
	if got := changeUsers(preview); !slices.Equal(got, []string{"add to channel:indirect"}) {
		t.Fatalf("changes = %v", got)
	}
	warnings := strings.Join(preview.Warnings, "\n")
	for _, want := range []string{"nobody@fysiksektionen.se", "@outsider", "1 nested"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings missing %q: %s", want, warnings)
		}
	}
	if !slices.Equal(api.added, []string{"indirect"}) || result["completed"] != float64(1) || result["failed"] != float64(0) {
		t.Fatalf("added=%v result=%v", api.added, result)
	}
	if len(api.teamAdded) != 0 {
		t.Fatal("channel addition changed team membership")
	}
	for name, params := range map[string]map[string]string{
		"missing target": {"group": "team"},
		"missing group":  {"target": "channel"},
	} {
		input["params"] = params
		if status, _ := dashboardRequest(t, p, "requester", http.MethodPost, "/admin/preview", input); status != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, status)
		}
	}
	input["params"], input["channel_id"] = map[string]string{"target": "channel", "group": "team"}, "other"
	if status, _ := dashboardRequest(t, p, "requester", http.MethodPost, "/admin/preview", input); status != http.StatusBadRequest {
		t.Errorf("unknown channel status %d", status)
	}
}

func TestDashboardGroupAddToTeam(t *testing.T) {
	p, api := newDashboardGroupAddPlugin(t)
	input := map[string]any{"action": groupAddDashboardAction, "team_id": "team", "params": map[string]string{"target": "team", "group": "team@fysiksektionen.se"}}
	preview, result := dashboardPreviewAndApply(t, p, "requester", input)
	if got := changeUsers(preview); !slices.Equal(got, []string{"add to team:outsider"}) {
		t.Fatalf("changes = %v", got)
	}
	if !slices.Contains(api.teamAdded, "outsider") || result["failed"] != float64(0) || len(api.added) != 0 {
		t.Fatalf("teamAdded=%v added=%v result=%v", api.teamAdded, api.added, result)
	}
	delete(api.teamPermissions, "requester")
	if status, _ := dashboardRequest(t, p, "requester", http.MethodPost, "/admin/preview", input); status != http.StatusForbidden {
		t.Fatalf("missing add permission status %d", status)
	}
}

func TestDashboardStatus(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	p.configuration.GoogleGroupsSyncServiceAccountKey = "secret-service-account-key"
	p.configuration.ErrorChannelID = model.NewId()
	syncRecord, _ := json.Marshal(googleGroupSync{GroupEmail: "g@example.org", TeamID: "team", ChannelID: "channel", DeadlineAt: 1})
	api.kv[googleGroupSyncKey("team", "channel", "g@example.org")] = syncRecord
	teamRecord, _ := json.Marshal(googleGroupSync{GroupEmail: "h@example.org", TeamID: "team"})
	api.kv[googleGroupSyncKey("team", "", "h@example.org")] = teamRecord
	for _, date := range []string{"2031-05-01", "2030-01-01"} {
		job := scheduledmembership.Job{ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam,
			TargetID: "team", CreatedBy: "admin", Selector: scheduledmembership.SelectorAll, Date: date, State: scheduledmembership.StatePending}
		if err := p.saveScheduledMembershipJob(job); err != nil {
			t.Fatal(err)
		}
	}
	p.configState.Record(nil)
	items := p.dashboardStatus(context.Background())
	values := map[string]string{}
	for _, item := range items {
		values[item.Label] = item.Value
	}
	for label, want := range map[string]string{
		"Configuration": "Valid", "Google service account key": "Configured", "Google admin e-mail": "Configured",
		"Error channel": "Configured", "Channel syncs": "1", "Team syncs": "1", "Expired syncs awaiting cleanup": "1",
		"Scheduled team removals": "2", "Next scheduled removal": "2030-01-01",
	} {
		if values[label] != want {
			t.Errorf("%s = %q, want %q", label, values[label], want)
		}
	}
	if data, _ := json.Marshal(items); strings.Contains(string(data), "secret-service-account-key") || len(items) > 20 {
		t.Fatalf("status leaks credentials or is too long: %s", data)
	}
}

func TestDashboardConfigurationStateRecordsInvalidSettings(t *testing.T) {
	p, api := newDefaultChannelTestPlugin(t)
	api.settings["GoogleGroupsSyncMode"] = "weekly"
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("accepted invalid sync mode")
	}
	if item := p.configState.StatusItem(); item.Level != dashboard.LevelError {
		t.Fatalf("status = %+v", item)
	}
}
