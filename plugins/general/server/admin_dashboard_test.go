package main

import (
	"bytes"
	"context"
	"errors"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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

type reactionBackfillAPI struct {
	*massAddDashboardAPI
	reactions   []*model.Reaction
	users       map[string]*model.User
	teamMembers map[string]bool
	channelAdds []string
}

func (a *reactionBackfillAPI) GetReactions(postID string) ([]*model.Reaction, *model.AppError) {
	if postID != "post" {
		return nil, nil
	}
	return a.reactions, nil
}
func (a *reactionBackfillAPI) GetChannel(id string) (*model.Channel, *model.AppError) {
	if id == "gone" {
		return nil, &model.AppError{StatusCode: http.StatusNotFound}
	}
	return &model.Channel{Id: id, TeamId: "team", Type: model.ChannelTypeOpen, DisplayName: "Channel " + id}, nil
}
func (a *reactionBackfillAPI) GetUser(id string) (*model.User, *model.AppError) {
	if user := a.users[id]; user != nil {
		return user, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *reactionBackfillAPI) GetTeamMember(_, userID string) (*model.TeamMember, *model.AppError) {
	if a.teamMembers[userID] {
		return &model.TeamMember{UserId: userID}, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *reactionBackfillAPI) GetChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	if a.members[channelID+":"+userID] {
		return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *reactionBackfillAPI) AddChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	a.channelAdds = append(a.channelAdds, channelID+":"+userID)
	a.members[channelID+":"+userID] = true
	return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
}

func reactionBackfillPlugin(enabled bool) (*Plugin, *reactionBackfillAPI) {
	base := &massAddDashboardAPI{kv: map[string][]byte{}, members: map[string]bool{"one:member": true}, permitted: true}
	api := &reactionBackfillAPI{massAddDashboardAPI: base,
		reactions: []*model.Reaction{
			{UserId: "new", EmojiName: "wave"}, {UserId: "new", EmojiName: "smile"}, {UserId: "member", EmojiName: "wave"},
			{UserId: "other-emoji", EmojiName: "heart"}, {UserId: "bot", EmojiName: "wave"}, {UserId: "deactivated", EmojiName: "wave"},
			{UserId: "outsider", EmojiName: "wave"},
		},
		users: map[string]*model.User{
			"new": {Id: "new", Username: "new"}, "member": {Id: "member", Username: "member"}, "other-emoji": {Id: "other-emoji", Username: "other"},
			"bot": {Id: "bot", Username: "bot", IsBot: true}, "deactivated": {Id: "deactivated", Username: "gone", DeleteAt: 1},
			"outsider": {Id: "outsider", Username: "outsider"},
		},
		teamMembers: map[string]bool{"new": true, "member": true, "other-emoji": true, "bot": true, "deactivated": true},
	}
	p := &Plugin{configuration: &configuration{ReactionChannelsEnabled: enabled, ReactionChannels: []reactionChannelRule{
		{PostID: "post", Emojis: []string{"wave", "smile"}, ChannelIDs: []string{"one", "gone"}},
		{PostID: "post", Emojis: []string{"heart"}, ChannelIDs: []string{"two"}},
	}}}
	p.SetAPI(api)
	return p, api
}

func TestReactionBackfillAddsReviewedReactors(t *testing.T) {
	p, api := reactionBackfillPlugin(true)
	w := massAddDashboardRequest(p, "admin", "preview", dashboard.Input{Action: reactionBackfillAction, Params: map[string]string{"rule": "1"}})
	var preview dashboard.Preview
	if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil || w.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", w.Code, w.Body)
	}
	got := []string{}
	for _, change := range preview.Changes {
		got = append(got, change.ChannelID+":"+change.UserID)
	}
	warnings := strings.Join(preview.Warnings, "\n")
	if !slices.Equal(got, []string{"one:new"}) || !strings.Contains(warnings, "@outsider") || !strings.Contains(warnings, "gone") || len(api.channelAdds) != 0 {
		t.Fatalf("wrong preview: %v warnings=%v adds=%v", got, preview.Warnings, api.channelAdds)
	}
	w = massAddDashboardRequest(p, "admin", "execute", map[string]string{"preview_id": preview.ID})
	var result map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &result)
	if w.Code != http.StatusOK || result["completed"] != float64(1) || result["failed"] != float64(0) || !slices.Equal(api.channelAdds, []string{"one:new"}) {
		t.Fatalf("wrong apply: %d %s adds=%v", w.Code, w.Body, api.channelAdds)
	}

	w = massAddDashboardRequest(p, "admin", "preview", dashboard.Input{Action: reactionBackfillAction, Params: map[string]string{"rule": "all"}})
	preview = dashboard.Preview{}
	_ = json.Unmarshal(w.Body.Bytes(), &preview)
	if w.Code != http.StatusOK || len(preview.Changes) != 1 || preview.Changes[0].ChannelID+":"+preview.Changes[0].UserID != "two:other-emoji" {
		t.Fatalf("wrong all-entries preview: %d %+v", w.Code, preview)
	}
}

func TestReactionBackfillValidationAndAvailability(t *testing.T) {
	for name, tc := range map[string]struct {
		enabled bool
		rule    string
		want    int
	}{
		"disabled":     {false, "1", http.StatusServiceUnavailable},
		"missing rule": {true, "", http.StatusBadRequest},
		"zero":         {true, "0", http.StatusBadRequest},
		"out of range": {true, "3", http.StatusBadRequest},
		"padded":       {true, "01", http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			p, api := reactionBackfillPlugin(tc.enabled)
			w := massAddDashboardRequest(p, "admin", "preview", dashboard.Input{Action: reactionBackfillAction, Params: map[string]string{"rule": tc.rule}})
			if w.Code != tc.want || len(api.kv) != 0 || len(api.channelAdds) != 0 {
				t.Fatalf("code=%d body=%s", w.Code, w.Body)
			}
		})
	}
}

func TestReactionRuleOptionsAndStatus(t *testing.T) {
	p, _ := reactionBackfillPlugin(true)
	options := p.reactionRuleOptions()
	if len(options) != 3 || options[0]["value"] != "all" || options[1]["value"] != "1" ||
		!strings.Contains(options[1]["label"].(string), "Channel one") || !strings.Contains(options[1]["label"].(string), ":wave:") {
		t.Fatalf("wrong options: %v", options)
	}
	p.configState.Record(errors.New("reaction channel entry 1 requires a post ID"))
	items := p.dashboardStatus(context.Background())
	values := map[string]string{}
	for _, item := range items {
		values[item.Label] = item.Value + "/" + item.Level
	}
	if values["Configuration"] != "Invalid settings/error" || values["Reaction channels"] != "On/ok" || values["Reaction channel entries"] != "2/info" || values["Mass add"] != "Off/off" {
		t.Fatalf("wrong status: %v", values)
	}
}
