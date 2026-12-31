package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
)

type adminActionsAPI struct {
	*massAddDashboardAPI
	channels   map[string]*model.Channel
	teams      map[string]*model.Team
	users      []*model.User
	posts      map[string][]*model.Post
	renames    []string
	failRename string
	updated    *model.Team
}

func newAdminActionsPlugin(config configuration) (*Plugin, *adminActionsAPI) {
	base := &massAddDashboardAPI{kv: map[string][]byte{}, members: map[string]bool{"existing": true}, permitted: true}
	api := &adminActionsAPI{
		massAddDashboardAPI: base,
		channels: map[string]*model.Channel{
			"ts":   {Id: "ts", TeamId: "team", Name: model.DefaultChannelName, DisplayName: "Town Square", Type: model.ChannelTypeOpen},
			"news": {Id: "news", TeamId: "team", Name: "news", DisplayName: "News", Type: model.ChannelTypeOpen},
			"old":  {Id: "old", TeamId: "team", Name: "taken", DisplayName: "Old", Type: model.ChannelTypeOpen, DeleteAt: 1},
			"priv": {Id: "priv", TeamId: "team", Name: "priv", DisplayName: "Private", Type: model.ChannelTypePrivate},
		},
		teams: map[string]*model.Team{
			"team":  {Id: "team", Name: "physics", DisplayName: "Physics"},
			"other": {Id: "other", Name: "taken-team", DisplayName: "Other"},
		},
		users: []*model.User{{Id: "existing"}, {Id: "member", Username: "member"}, {Id: "guest", Roles: model.SystemGuestRoleId}, {Id: "bot", IsBot: true}},
		posts: map[string][]*model.Post{},
	}
	p := &Plugin{configuration: &config}
	p.SetAPI(api)
	return p, api
}

func (a *adminActionsAPI) GetTeam(id string) (*model.Team, *model.AppError) {
	if team, ok := a.teams[id]; ok {
		clone := *team
		return &clone, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *adminActionsAPI) GetTeamByName(name string) (*model.Team, *model.AppError) {
	for _, team := range a.teams {
		if team.Name == name {
			return a.GetTeam(team.Id)
		}
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *adminActionsAPI) UpdateTeam(team *model.Team) (*model.Team, *model.AppError) {
	a.updated = team
	return team, nil
}
func (a *adminActionsAPI) GetChannel(id string) (*model.Channel, *model.AppError) {
	if channel, ok := a.channels[id]; ok {
		clone := *channel
		return &clone, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *adminActionsAPI) GetChannelByName(teamID, name string, includeDeleted bool) (*model.Channel, *model.AppError) {
	for _, channel := range a.channels {
		if channel.TeamId == teamID && channel.Name == name && (includeDeleted || channel.DeleteAt == 0) {
			return a.GetChannel(channel.Id)
		}
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *adminActionsAPI) UpdateChannel(channel *model.Channel) (*model.Channel, *model.AppError) {
	if channel.Id == a.failRename {
		return nil, &model.AppError{StatusCode: http.StatusInternalServerError}
	}
	for _, other := range a.channels {
		if other.Id != channel.Id && other.TeamId == channel.TeamId && other.Name == channel.Name {
			return nil, &model.AppError{StatusCode: http.StatusBadRequest}
		}
	}
	a.channels[channel.Id] = channel
	a.renames = append(a.renames, channel.Id+"="+channel.Name)
	return channel, nil
}
func (a *adminActionsAPI) GetUsersInTeam(string, int, int) ([]*model.User, *model.AppError) {
	return a.users, nil
}
func (a *adminActionsAPI) GetUser(id string) (*model.User, *model.AppError) {
	return &model.User{Id: id, Username: "user-" + id}, nil
}
func (a *adminActionsAPI) GetPublicChannelsForTeam(teamID string, page, _ int) ([]*model.Channel, *model.AppError) {
	var channels []*model.Channel
	for _, id := range []string{"news", "ts"} {
		if channel := a.channels[id]; page == 0 && channel.TeamId == teamID {
			channels = append(channels, channel)
		}
	}
	return channels, nil
}
func (a *adminActionsAPI) GetPostsForChannel(channelID string, page, perPage int) (*model.PostList, *model.AppError) {
	return a.postPage(channelID, page*perPage, perPage), nil
}
func (a *adminActionsAPI) GetPostsBefore(channelID, postID string, _, perPage int) (*model.PostList, *model.AppError) {
	index := slices.IndexFunc(a.posts[channelID], func(post *model.Post) bool { return post.Id == postID })
	return a.postPage(channelID, index+1, perPage), nil
}
func (a *adminActionsAPI) postPage(channelID string, start, perPage int) *model.PostList {
	list := model.NewPostList()
	posts := a.posts[channelID]
	for _, post := range posts[min(start, len(posts)):min(start+perPage, len(posts))] {
		list.AddPost(post)
		list.AddOrder(post.Id)
	}
	return list
}
func (a *adminActionsAPI) GetConfig() *model.Config {
	config := &model.Config{}
	config.SetDefaults()
	*config.ServiceSettings.SiteURL = "https://chat.example/"
	return config
}

func adminActionResult(t *testing.T, p *Plugin, input dashboard.Input) (*dashboard.Preview, map[string]any) {
	t.Helper()
	w := massAddDashboardRequest(p, "admin", "preview", input)
	var preview dashboard.Preview
	if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil || w.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", w.Code, w.Body)
	}
	w = massAddDashboardRequest(p, "admin", "execute", map[string]string{"preview_id": preview.ID})
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != http.StatusOK {
		t.Fatalf("execute failed: %d %s", w.Code, w.Body)
	}
	return &preview, result
}

func TestTownSquareSwitchRenamesAndAddsNonGuests(t *testing.T) {
	p, api := newAdminActionsPlugin(configuration{TownSquareSwitchEnabled: true})
	input := dashboard.Input{Action: townSquareSwitchAction, TeamID: "team", ChannelID: "news"}
	for name, want := range map[string]int{"": http.StatusBadRequest, "Taken": http.StatusConflict, model.DefaultChannelName: http.StatusBadRequest} {
		input.Name = name
		if w := massAddDashboardRequest(p, "admin", "preview", input); w.Code != want {
			t.Fatalf("name %q: got %d %s", name, w.Code, w.Body)
		}
	}
	input.Name = " Old-Town "
	preview, result := adminActionResult(t, p, input)
	if len(preview.Changes) != 4 || result["completed"] != float64(4) || result["failed"] != float64(0) {
		t.Fatalf("preview=%+v result=%v", preview.Changes, result)
	}
	if !slices.Equal(api.renames, []string{"ts=old-town", "news=" + model.DefaultChannelName}) {
		t.Fatalf("renames=%v", api.renames)
	}
	if !slices.Equal(api.added, []string{"news:bot", "news:member"}) {
		t.Fatalf("guests must be skipped and bots added: %v", api.added)
	}
}

func TestTownSquareSwitchRollsBackFailedRename(t *testing.T) {
	p, api := newAdminActionsPlugin(configuration{TownSquareSwitchEnabled: true})
	api.failRename = "news"
	_, result := adminActionResult(t, p, dashboard.Input{Action: townSquareSwitchAction, TeamID: "team", ChannelID: "news", Name: "old-town"})
	if result["completed"] != float64(0) || !strings.Contains(result["message"].(string), "restored") ||
		api.channels["ts"].Name != model.DefaultChannelName || len(api.added) != 0 {
		t.Fatalf("result=%v renames=%v added=%v", result, api.renames, api.added)
	}
}

func TestTeamRenameValidatesAndUpdatesName(t *testing.T) {
	p, api := newAdminActionsPlugin(configuration{TeamRenameEnabled: true})
	for name, want := range map[string]int{"physics": http.StatusBadRequest, "taken-team": http.StatusConflict, "api": http.StatusBadRequest, "a": http.StatusBadRequest} {
		if w := massAddDashboardRequest(p, "admin", "preview", dashboard.Input{Action: teamRenameAction, TeamID: "team", Name: name}); w.Code != want {
			t.Fatalf("name %q: got %d %s", name, w.Code, w.Body)
		}
	}
	_, result := adminActionResult(t, p, dashboard.Input{Action: teamRenameAction, TeamID: "team", Name: "Fysik"})
	if result["completed"] != float64(1) || api.updated == nil || api.updated.Name != "fysik" || api.updated.Id != "team" || api.updated.DisplayName != "Physics" {
		t.Fatalf("result=%v updated=%+v", result, api.updated)
	}
}

func postSearch(p *Plugin, user string, body any) (int, map[string]any) {
	w := massAddDashboardRequest(p, user, "post-search", body)
	var response map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	return w.Code, response
}

func TestPostSearchReturnsNewestMatchesAcrossChannels(t *testing.T) {
	p, api := newAdminActionsPlugin(configuration{PostSearchEnabled: true})
	defer func(size int) { postSearchPageSize = size }(postSearchPageSize)
	postSearchPageSize = 7
	// Newest first, like Mattermost's post lists. News has the even timestamps
	// and private has the odd ones, so the newest 100 interleave across pages.
	for i := 300; i > 0; i-- {
		channel := map[bool]string{true: "news", false: "priv"}[i%2 == 0]
		message := fmt.Sprintf("Order %d", i)
		if i%10 == 0 {
			message = "unrelated"
		}
		post := &model.Post{Id: fmt.Sprintf("post%03d", i), ChannelId: channel, UserId: "u1", CreateAt: int64(i), Message: message}
		if i == 299 {
			post.Type = model.PostTypeJoinChannel
		}
		api.posts[channel] = append(api.posts[channel], post)
	}
	status, response := postSearch(p, "admin", map[string]any{"pattern": `(?i)^order \d+$`, "team_ids": []string{"team"}, "channel_ids": []string{"priv", "news"}})
	if status != http.StatusOK || response["truncated"] != true || response["channels"] != float64(3) {
		t.Fatalf("status=%d response=%v", status, response)
	}
	results := response["results"].([]any)
	if len(results) != postSearchLimit {
		t.Fatalf("got %d results", len(results))
	}
	first := results[0].(map[string]any)
	if first["id"] != "post298" || first["username"] != "user-u1" || first["team"] != "Physics" || first["permalink"] != "https://chat.example/physics/pl/post298" {
		t.Fatalf("first=%v", first)
	}
	for i, entry := range results {
		createAt := entry.(map[string]any)["create_at"].(float64)
		if int(createAt)%10 == 0 || createAt == 299 || (i > 0 && createAt >= results[i-1].(map[string]any)["create_at"].(float64)) {
			t.Fatalf("result %d is out of order or should not match: %v", i, entry)
		}
	}
}

func TestPostSearchValidation(t *testing.T) {
	p, _ := newAdminActionsPlugin(configuration{PostSearchEnabled: true})
	for name, tc := range map[string]struct {
		user string
		body any
		want int
	}{
		"ordinary user": {"user", map[string]any{"pattern": "x", "team_ids": []string{"team"}}, http.StatusForbidden},
		"bad regex":     {"admin", map[string]any{"pattern": "(", "team_ids": []string{"team"}}, http.StatusBadRequest},
		"no scope":      {"admin", map[string]any{"pattern": "x"}, http.StatusBadRequest},
		"unknown team":  {"admin", map[string]any{"pattern": "x", "team_ids": []string{"missing"}}, http.StatusBadRequest},
		"unknown field": {"admin", map[string]any{"pattern": "x", "team_ids": []string{"team"}, "extra": true}, http.StatusBadRequest},
	} {
		if status, response := postSearch(p, tc.user, tc.body); status != tc.want {
			t.Fatalf("%s: status=%d response=%v", name, status, response)
		}
	}
	p.configuration.PostSearchEnabled = false
	if status, _ := postSearch(p, "admin", map[string]any{"pattern": "x", "team_ids": []string{"team"}}); status != http.StatusServiceUnavailable {
		t.Fatalf("disabled search returned %d", status)
	}
}
