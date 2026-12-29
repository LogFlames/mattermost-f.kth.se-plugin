package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/groupapi"
	"github.com/mattermost/mattermost/server/public/model"
)

type syncNotificationTestAPI struct {
	*googleGroupSyncTestAPI
	posts   []*model.Post
	dmUsers []string
	failDM  bool
	logged  []string
	siteURL string
}

func (a *syncNotificationTestAPI) GetConfig() *model.Config {
	return &model.Config{ServiceSettings: model.ServiceSettings{SiteURL: &a.siteURL}}
}

func (a *syncNotificationTestAPI) GetDirectChannel(userID1, userID2 string) (*model.Channel, *model.AppError) {
	if a.failDM {
		return nil, testAppError(http.StatusInternalServerError)
	}
	a.dmUsers = append(a.dmUsers, userID1, userID2)
	return &model.Channel{Id: "dm"}, nil
}

func (a *syncNotificationTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.posts = append(a.posts, post)
	return post, nil
}

func (a *syncNotificationTestAPI) LogError(message string, _ ...any) {
	a.logged = append(a.logged, message)
}

func TestGoogleChannelSyncAdditionNotifications(t *testing.T) {
	base := &categoryTestAPI{
		kv:      map[string][]byte{},
		channel: model.Channel{Id: "channel", Name: "physics-chat"},
	}
	api := &syncNotificationTestAPI{siteURL: "https://mattermost.example/subpath/", googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
		categoryTestAPI: base,
		users: map[string]*model.User{
			"member@example.org": {Id: "member", Email: "member@example.org"},
		},
		usersByID:      map[string]*model.User{"creator": {Id: "creator", Username: "alice"}},
		teamMembers:    map[string]*model.TeamMember{"member": {TeamId: "team", UserId: "member"}},
		channelMembers: map[string]*model.ChannelMember{},
	}}
	p := &Plugin{
		pluginBot: model.Bot{UserId: "bot"},
		configuration: &configuration{ChannelSyncEnabled: true,
			GoogleGroupsSyncAddedDMText: "Custom: {{channel}}; group {{group}}; ask {{creator}}."},
	}
	p.SetAPI(api)
	job := googleGroupSync{TeamID: "team", ChannelID: "channel", CreatedBy: "creator", GroupEmail: "group@example.org"}
	snapshot := &groupapi.Snapshot{Members: []groupapi.Member{{Email: "member@example.org", Type: "USER"}}}

	if added, err := p.syncGoogleGroupMembers(snapshot, job, false); err != nil || added != 1 || len(api.posts) != 0 {
		t.Fatalf("initial sync: added=%d err=%v posts=%d", added, err, len(api.posts))
	}
	if added, err := p.syncGoogleGroupMembers(snapshot, job, true); err != nil || added != 0 || len(api.posts) != 0 {
		t.Fatalf("unchanged sync: added=%d err=%v posts=%d", added, err, len(api.posts))
	}
	delete(api.channelMembers, "member")
	if added, err := p.syncGoogleGroupMembers(snapshot, job, true); err != nil || added != 1 {
		t.Fatalf("later sync: added=%d err=%v", added, err)
	}
	if len(api.posts) != 1 || api.posts[0].UserId != "bot" || api.posts[0].ChannelId != "dm" ||
		!strings.Contains(api.posts[0].Message, "[~physics-chat](https://mattermost.example/subpath/physics/channels/physics-chat)") ||
		!strings.Contains(api.posts[0].Message, "@alice") ||
		!strings.Contains(api.posts[0].Message, "group group@example.org") ||
		!strings.Contains(api.posts[0].Message, "Custom:") ||
		len(api.dmUsers) != 2 || api.dmUsers[0] != "bot" || api.dmUsers[1] != "member" {
		t.Fatalf("incorrect notification: posts=%+v dm users=%v", api.posts, api.dmUsers)
	}

	api.users["new@example.org"] = &model.User{Id: "new", Email: "new@example.org"}
	api.teamMembers["new"] = &model.TeamMember{TeamId: "team", UserId: "new"}
	snapshot.Members = append(snapshot.Members, groupapi.Member{Email: "new@example.org", Type: "USER"})
	if added, err := p.syncGoogleGroupMembers(snapshot, job, true); err != nil || added != 1 ||
		len(api.posts) != 2 || api.dmUsers[3] != "new" {
		t.Fatalf("first-time later addition: added=%d err=%v posts=%d recipients=%v", added, err, len(api.posts), api.dmUsers)
	}

	delete(api.channelMembers, "member")
	api.failDM = true
	if added, err := p.syncGoogleGroupMembers(snapshot, job, true); err != nil || added != 1 {
		t.Fatalf("DM failure must not undo membership: added=%d err=%v", added, err)
	}
	if len(api.logged) != 1 || !strings.Contains(api.logged[0], "notification") {
		t.Fatalf("DM failure not reported: %v", api.logged)
	}
}

func TestGoogleChannelSyncNotificationAddsGroupToOlderTemplate(t *testing.T) {
	api := &syncNotificationTestAPI{googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
		categoryTestAPI: &categoryTestAPI{channel: model.Channel{Id: "channel", Name: "physics-chat"}},
		usersByID:       map[string]*model.User{"creator": {Id: "creator", Username: "alice"}},
	}}
	p := &Plugin{pluginBot: model.Bot{UserId: "bot"}, configuration: &configuration{
		GoogleGroupsSyncAddedDMText: "Custom: {{channel}}; ask {{creator}}.",
	}}
	p.SetAPI(api)
	job := googleGroupSync{TeamID: "team", ChannelID: "channel", CreatedBy: "creator", GroupEmail: "group@example.org"}
	if err := p.notifyGoogleGroupSyncAddition(job, "member"); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 1 || !strings.Contains(api.posts[0].Message, "Google Group: group@example.org") {
		t.Fatalf("group address missing from older template: %+v", api.posts)
	}
}

func TestGoogleChannelSyncNotificationConfiguration(t *testing.T) {
	p, api := newDefaultChannelTestPlugin(t)
	api.settings["GoogleGroupsSyncAddedDMText"] = "Missing the creator: {{channel}}"
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("accepted a DM template without the creator")
	}
	api.settings["GoogleGroupsSyncAddedDMText"] = "Missing the channel: {{creator}}"
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("accepted a DM template without the channel")
	}
	api.settings["GoogleGroupsSyncAddedDMText"] = ""
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatalf("empty template should use the default: %v", err)
	}
}

func TestGoogleTeamSyncAdditionNotifications(t *testing.T) {
	api := &syncNotificationTestAPI{siteURL: "https://mattermost.example/subpath", googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
		categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}},
		users:           map[string]*model.User{"member@example.org": {Id: "member", Email: "member@example.org"}},
		usersByID:       map[string]*model.User{"creator": {Id: "creator", Username: "alice"}},
		teamMembers:     map[string]*model.TeamMember{},
	}}
	p := &Plugin{pluginBot: model.Bot{UserId: "bot"}, configuration: &configuration{
		ChannelSyncEnabled:              true,
		GoogleGroupsTeamSyncAddedDMText: "Custom: {{team}}; group {{group}}; ask {{creator}}.",
	}}
	p.SetAPI(api)
	job := googleGroupSync{TeamID: "team", CreatedBy: "creator", GroupEmail: "group@example.org"}
	snapshot := &groupapi.Snapshot{Members: []groupapi.Member{{Email: "member@example.org", Type: "USER"}}}

	if added, err := p.syncGoogleGroupTeamMembersUntil(snapshot, job, false); err != nil || added != 1 || len(api.posts) != 0 {
		t.Fatalf("initial team sync: added=%d err=%v posts=%d", added, err, len(api.posts))
	}
	if added, err := p.syncGoogleGroupTeamMembersUntil(snapshot, job, true); err != nil || added != 0 || len(api.posts) != 0 {
		t.Fatalf("unchanged team sync: added=%d err=%v posts=%d", added, err, len(api.posts))
	}
	delete(api.teamMembers, "member")
	if added, err := p.syncGoogleGroupTeamMembersUntil(snapshot, job, true); err != nil || added != 1 {
		t.Fatalf("later team sync: added=%d err=%v", added, err)
	}
	if len(api.posts) != 1 || api.posts[0].UserId != "bot" || api.posts[0].ChannelId != "dm" ||
		!strings.Contains(api.posts[0].Message, "[Physics](https://mattermost.example/subpath/physics)") ||
		!strings.Contains(api.posts[0].Message, "@alice") ||
		!strings.Contains(api.posts[0].Message, "group group@example.org") ||
		len(api.dmUsers) != 2 || api.dmUsers[0] != "bot" || api.dmUsers[1] != "member" {
		t.Fatalf("incorrect team notification: posts=%+v dm users=%v", api.posts, api.dmUsers)
	}
	p.setConfiguration(&configuration{ChannelSyncEnabled: true,
		GoogleGroupsTeamSyncAddedDMText: "Custom: {{team}}; ask {{creator}}."})
	delete(api.teamMembers, "member")
	if added, err := p.syncGoogleGroupTeamMembersUntil(snapshot, job, true); err != nil || added != 1 ||
		len(api.posts) != 2 || !strings.Contains(api.posts[1].Message, "Google Group: group@example.org") {
		t.Fatalf("team message without group placeholder: added=%d err=%v posts=%+v", added, err, api.posts)
	}
	delete(api.teamMembers, "member")
	api.failDM = true
	if added, err := p.syncGoogleGroupTeamMembersUntil(snapshot, job, true); err != nil || added != 1 {
		t.Fatalf("DM failure must not undo team membership: added=%d err=%v", added, err)
	}
	if len(api.logged) != 1 || !strings.Contains(api.logged[0], "notification") {
		t.Fatalf("team DM failure not reported: %v", api.logged)
	}
}

func TestGoogleTeamSyncNotificationConfiguration(t *testing.T) {
	p, api := newDefaultChannelTestPlugin(t)
	for _, text := range []string{"{{team}}", "{{creator}}"} {
		api.settings["GoogleGroupsTeamSyncAddedDMText"] = text
		if err := p.OnConfigurationChange(); err == nil {
			t.Fatalf("accepted team DM template %q without both required placeholders", text)
		}
	}
	api.settings["GoogleGroupsTeamSyncAddedDMText"] = "{{team}} {{creator}} {{group}}"
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatalf("valid team template rejected: %v", err)
	}
	api.settings["GoogleGroupsTeamSyncAddedDMText"] = ""
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatalf("empty team template should use the default: %v", err)
	}
}
