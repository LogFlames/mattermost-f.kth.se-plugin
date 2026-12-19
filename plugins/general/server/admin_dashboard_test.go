package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type massAddDashboardAPI struct {
	plugin.API
	kv          map[string][]byte
	members     map[string]bool
	added       []string
	failAdd     string
	permitted   bool
	membershipE bool
}

func (a *massAddDashboardAPI) LogInfo(string, ...any)  {}
func (a *massAddDashboardAPI) LogError(string, ...any) {}
func (a *massAddDashboardAPI) LogDebug(string, ...any) {}
func (a *massAddDashboardAPI) LogWarn(string, ...any)  {}
func (a *massAddDashboardAPI) HasPermissionTo(userID string, permission *model.Permission) bool {
	return userID == "admin" && permission == model.PermissionManageSystem
}
func (a *massAddDashboardAPI) HasPermissionToChannel(userID, _ string, _ *model.Permission) bool {
	return userID == "admin" && a.permitted
}
func (a *massAddDashboardAPI) GetTeam(id string) (*model.Team, *model.AppError) {
	return &model.Team{Id: id, DisplayName: "Team"}, nil
}
func (a *massAddDashboardAPI) GetChannel(id string) (*model.Channel, *model.AppError) {
	return &model.Channel{Id: id, TeamId: "team", Type: model.ChannelTypeOpen, DisplayName: "Channel"}, nil
}
func (a *massAddDashboardAPI) GetUsersInTeam(string, int, int) ([]*model.User, *model.AppError) {
	return []*model.User{{Id: "admin"}, {Id: "existing"}, {Id: "new"}, {Id: "late"}, {Id: "deleted", DeleteAt: 1}}, nil
}
func (a *massAddDashboardAPI) GetChannelMember(_, userID string) (*model.ChannelMember, *model.AppError) {
	if a.membershipE {
		return nil, &model.AppError{StatusCode: http.StatusServiceUnavailable}
	}
	if a.members[userID] {
		return &model.ChannelMember{UserId: userID}, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *massAddDashboardAPI) GetTeamMember(_, userID string) (*model.TeamMember, *model.AppError) {
	return &model.TeamMember{UserId: userID}, nil
}
func (a *massAddDashboardAPI) GetUser(id string) (*model.User, *model.AppError) {
	return &model.User{Id: id}, nil
}
func (a *massAddDashboardAPI) AddUserToChannel(channelID, userID, _ string) (*model.ChannelMember, *model.AppError) {
	if userID == a.failAdd {
		return nil, &model.AppError{StatusCode: http.StatusServiceUnavailable}
	}
	a.added = append(a.added, channelID+":"+userID)
	return &model.ChannelMember{UserId: userID}, nil
}
func (a *massAddDashboardAPI) KVSetWithExpiry(key string, data []byte, _ int64) *model.AppError {
	a.kv[key] = bytes.Clone(data)
	return nil
}
func (a *massAddDashboardAPI) KVGet(key string) ([]byte, *model.AppError) {
	return bytes.Clone(a.kv[key]), nil
}
func (a *massAddDashboardAPI) KVSetWithOptions(key string, data []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
	if !bytes.Equal(a.kv[key], options.OldValue) {
		return false, nil
	}
	a.kv[key] = bytes.Clone(data)
	return true, nil
}

func massAddDashboardPlugin(enabled bool) (*Plugin, *massAddDashboardAPI) {
	api := &massAddDashboardAPI{kv: map[string][]byte{}, members: map[string]bool{"existing": true}, permitted: true}
	p := &Plugin{configuration: &configuration{MassAddEnabled: enabled}}
	p.SetAPI(api)
	return p, api
}

func massAddDashboardRequest(p *Plugin, user, endpoint string, body any) *httptest.ResponseRecorder {
	data, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, "/admin/"+endpoint, bytes.NewReader(data))
	r.Header.Set("Mattermost-User-Id", user)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	return w
}

func TestMassAddDashboardAppliesOnlyReviewedMissingMembers(t *testing.T) {
	p, api := massAddDashboardPlugin(true)
	input := dashboard.Input{Action: "mass_add", TeamID: "team", ChannelID: "channel"}
	w := massAddDashboardRequest(p, "admin", "preview", input)
	var preview dashboard.Preview
	if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil || w.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", w.Code, w.Body)
	}
	got := []string{}
	for _, change := range preview.Changes {
		got = append(got, change.UserID)
	}
	if !slices.Equal(got, []string{"late", "new"}) || len(api.added) != 0 {
		t.Fatalf("preview must list only missing active members and write nothing: %v added=%v", got, api.added)
	}
	api.failAdd = "late"
	w = massAddDashboardRequest(p, "admin", "execute", map[string]string{"preview_id": preview.ID})
	var result map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &result)
	if w.Code != http.StatusOK || result["completed"] != float64(1) || result["failed"] != float64(1) || !slices.Equal(api.added, []string{"channel:new"}) {
		t.Fatalf("wrong partial result: %d %s added=%v", w.Code, w.Body, api.added)
	}
	if w := massAddDashboardRequest(p, "admin", "execute", map[string]string{"preview_id": preview.ID}); w.Code != http.StatusConflict || len(api.added) != 1 {
		t.Fatalf("confirmation replayed: %d %s", w.Code, w.Body)
	}
}

func TestMassAddDashboardAuthorizationAndAvailability(t *testing.T) {
	input := dashboard.Input{Action: "mass_add", TeamID: "team", ChannelID: "channel"}
	for name, tc := range map[string]struct {
		enabled, permitted, membershipError bool
		user                                string
		want                                int
	}{
		"disabled":          {false, true, false, "admin", http.StatusServiceUnavailable},
		"anonymous":         {true, true, false, "", http.StatusUnauthorized},
		"ordinary user":     {true, true, false, "user", http.StatusForbidden},
		"no channel rights": {true, false, false, "admin", http.StatusForbidden},
		"membership error":  {true, true, true, "admin", http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			p, api := massAddDashboardPlugin(tc.enabled)
			api.permitted, api.membershipE = tc.permitted, tc.membershipError
			if w := massAddDashboardRequest(p, tc.user, "preview", input); w.Code != tc.want || len(api.added) != 0 || len(api.kv) != 0 {
				t.Fatalf("code=%d body=%s kv=%d added=%v", w.Code, w.Body, len(api.kv), api.added)
			}
		})
	}
}
