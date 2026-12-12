package channelselector

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type consoleTestAPI struct {
	plugin.API
	teams    []*model.Team
	channels map[string][]*model.Channel
	members  map[string][]*model.ChannelMember
	fail     string
	logs     int
}

func (a *consoleTestAPI) HasPermissionTo(userID string, permission *model.Permission) bool {
	return userID == "admin" && permission == model.PermissionManageSystem
}
func (a *consoleTestAPI) GetTeamsForUser(string) ([]*model.Team, *model.AppError) {
	if a.fail == "teams" {
		return nil, &model.AppError{StatusCode: http.StatusInternalServerError}
	}
	return a.teams, nil
}
func (a *consoleTestAPI) GetChannelsForTeamForUser(teamID, _ string, _ bool) ([]*model.Channel, *model.AppError) {
	if a.fail == "channels" {
		return nil, &model.AppError{StatusCode: http.StatusInternalServerError}
	}
	return a.channels[teamID], nil
}
func (a *consoleTestAPI) GetChannelMembersForUser(teamID, _ string, page, perPage int) ([]*model.ChannelMember, *model.AppError) {
	if a.fail == "members" {
		return nil, &model.AppError{StatusCode: http.StatusInternalServerError}
	}
	members := a.members[teamID]
	start := page * perPage
	if start >= len(members) {
		return nil, nil
	}
	end := start + perPage
	if end > len(members) {
		end = len(members)
	}
	return members[start:end], nil
}
func (a *consoleTestAPI) LogError(string, ...any) { a.logs++ }

func consoleRequest(p *Feature, method, user string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/notification-free-channels", nil)
	if user != "" {
		req.Header.Set("Mattermost-User-Id", user)
	}
	response := httptest.NewRecorder()
	p.ServeHTTP(response, req)
	return response
}

func TestConsoleAuthorizationAndReadOnly(t *testing.T) {
	api := &consoleTestAPI{}
	p := newTestFeature(api, Config{}, "bot", "reporter")
	for _, tc := range []struct {
		method, user string
		status       int
	}{
		{http.MethodGet, "", http.StatusUnauthorized},
		{http.MethodGet, "user", http.StatusForbidden},
		{http.MethodPost, "admin", http.StatusMethodNotAllowed},
		{http.MethodDelete, "admin", http.StatusMethodNotAllowed},
	} {
		res := consoleRequest(p, tc.method, tc.user)
		if res.Code != tc.status {
			t.Errorf("%s as %s: got %d, want %d", tc.method, tc.user, res.Code, tc.status)
		}
		if tc.status == http.StatusMethodNotAllowed && res.Header().Get("Allow") != "GET" {
			t.Errorf("unexpected Allow header: %q", res.Header().Get("Allow"))
		}
	}
}

func TestConsoleCurrentChannelsAndSettings(t *testing.T) {
	api := &consoleTestAPI{
		teams: []*model.Team{{Id: "one", Name: "one", DisplayName: "Team One"}, {Id: "two", Name: "two", DisplayName: "Team Two"}},
		channels: map[string][]*model.Channel{
			"one": {
				{Id: "admin", TeamId: "one", Name: "admin", DisplayName: "Admin", Type: model.ChannelTypeOpen, DefaultCategoryName: "Info"},
				{Id: "ordinary", TeamId: "one", Name: "ordinary", Type: model.ChannelTypeOpen},
				{Id: "town", TeamId: "one", Name: model.DefaultChannelName, Type: model.ChannelTypeOpen},
				{Id: "archived", TeamId: "one", Name: "archived", Type: model.ChannelTypePrivate, DeleteAt: 1},
				{Id: "direct", TeamId: "one", Name: "direct", Type: model.ChannelTypeDirect},
			},
			"two": {{Id: "private", TeamId: "two", Name: "private", Type: model.ChannelTypePrivate}},
		},
		members: map[string][]*model.ChannelMember{
			"one": {{ChannelId: "admin", SchemeAdmin: true}, {ChannelId: "ordinary"}, {ChannelId: "town", SchemeAdmin: true}, {ChannelId: "archived", SchemeAdmin: true}, {ChannelId: "direct", SchemeAdmin: true}},
			"two": {{ChannelId: "private", SchemeAdmin: true}},
		},
	}
	p := newTestFeature(api, Config{Enabled: true, IncludeTownSquare: true}, "bot", "reporter")
	check := func(wantIDs string, enabled bool) {
		t.Helper()
		res := consoleRequest(p, http.MethodGet, "admin")
		if res.Code != http.StatusOK {
			t.Fatalf("status %d: %s", res.Code, res.Body)
		}
		var result struct {
			Channels []*model.ChannelWithTeamData `json:"channels"`
			Enabled  bool                         `json:"enabled"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, channel := range result.Channels {
			ids = append(ids, channel.Id)
			if channel.Id == "admin" && (channel.TeamDisplayName != "Team One" || channel.DefaultCategoryName != "Info") {
				t.Fatalf("missing hierarchy data: %+v", channel)
			}
		}
		if strings.Join(ids, ",") != wantIDs || result.Enabled != enabled {
			t.Fatalf("channels %v, enabled %v; want %s, %v", ids, result.Enabled, wantIDs, enabled)
		}
	}
	check("admin,town,private", true)
	p.Configure(Config{Enabled: false, IncludeTownSquare: false})
	api.members["one"][0].SchemeAdmin = false
	api.members["one"][1].SchemeAdmin = true
	check("ordinary,private", false)
}

func TestConsoleReadsAllMembershipPagesAndReportsErrors(t *testing.T) {
	api := &consoleTestAPI{
		teams:    []*model.Team{{Id: "team"}},
		channels: map[string][]*model.Channel{"team": {{Id: "last", Type: model.ChannelTypeOpen}}},
		members:  map[string][]*model.ChannelMember{"team": {}},
	}
	for i := 0; i < pageSize; i++ {
		api.members["team"] = append(api.members["team"], &model.ChannelMember{ChannelId: "other"})
	}
	api.members["team"] = append(api.members["team"], &model.ChannelMember{ChannelId: "last", SchemeAdmin: true})
	p := newTestFeature(api, Config{}, "bot", "reporter")
	res := consoleRequest(p, http.MethodGet, "admin")
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"id":"last"`) {
		t.Fatalf("second page omitted: %d %s", res.Code, res.Body)
	}
	for _, failure := range []string{"teams", "channels", "members"} {
		api.fail = failure
		res = consoleRequest(p, http.MethodGet, "admin")
		if res.Code != http.StatusInternalServerError || !strings.Contains(res.Body.String(), "Could not load") {
			t.Fatalf("%s failure: %d %s", failure, res.Code, res.Body)
		}
	}
	if api.logs != 3 {
		t.Fatalf("logged %d failures, want 3", api.logs)
	}
}
