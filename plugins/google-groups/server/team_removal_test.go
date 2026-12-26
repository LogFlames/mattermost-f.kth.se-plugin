package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/scheduledmembership"
	"github.com/mattermost/mattermost/server/public/model"
)

type teamRemovalTestAPI struct {
	*syncNotificationTestAPI
	teamUsers []*model.User
}

func (a *teamRemovalTestAPI) GetUsersInTeam(_ string, page, perPage int) ([]*model.User, *model.AppError) {
	var users []*model.User
	for _, user := range a.teamUsers {
		if a.teamMembers[user.Id] != nil {
			users = append(users, user)
		}
	}
	start := min(page*perPage, len(users))
	return users[start:min(start+perPage, len(users))], nil
}

func (a *teamRemovalTestAPI) GetDirectChannel(_, userID string) (*model.Channel, *model.AppError) {
	return &model.Channel{Id: "dm_" + userID}, nil
}

// dmRecipients returns the users that received a bot DM containing text.
func (a *teamRemovalTestAPI) dmRecipients(text string) []string {
	var users []string
	for _, post := range a.posts {
		if strings.HasPrefix(post.ChannelId, "dm_") && strings.Contains(post.Message, text) {
			users = append(users, strings.TrimPrefix(post.ChannelId, "dm_"))
		}
	}
	return users
}

func newTeamRemovalTestPlugin(t *testing.T) (*Plugin, *teamRemovalTestAPI) {
	t.Helper()
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	fresh := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	users := []*model.User{
		{Id: "admin", Username: "admin", Email: "admin@example.org", CreateAt: old},
		{Id: "official", Username: "official", Email: "official@example.org", CreateAt: old},
		{Id: "kept", Username: "kept", Email: "kept@example.org", CreateAt: old},
		{Id: "student", Username: "student", Email: "student@example.org", CreateAt: fresh},
		{Id: "bot1", Username: "bot1", IsBot: true, CreateAt: old},
		{Id: "helper", Username: "helper", Email: "helper@example.org", CreateAt: old},
	}
	api := &teamRemovalTestAPI{teamUsers: users, syncNotificationTestAPI: &syncNotificationTestAPI{
		siteURL: "https://mattermost.example",
		googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
			categoryTestAPI: &categoryTestAPI{
				kv:      map[string][]byte{},
				channel: model.Channel{Id: "channel", Name: "general", TeamId: "team", Type: model.ChannelTypeOpen},
			},
			usersByID:       map[string]*model.User{},
			usersByName:     map[string]*model.User{},
			teamMembers:     map[string]*model.TeamMember{},
			channelMembers:  map[string]*model.ChannelMember{"admin": {ChannelId: "channel", UserId: "admin"}},
			systemAdmins:    map[string]bool{"admin": true},
			teamPermissions: map[string]map[*model.Permission]bool{"admin": {model.PermissionRemoveUserFromTeam: true}},
		},
	}}
	for _, user := range users {
		api.usersByID[user.Id] = user
		api.usersByName[user.Username] = user
		api.teamMembers[user.Id] = &model.TeamMember{TeamId: "team", UserId: user.Id}
	}
	p := &Plugin{pluginBot: model.Bot{UserId: "bot"}, configuration: &configuration{
		ChannelSyncEnabled: true, GoogleGroupsSyncDomain: "example.org", GoogleGroupsSyncAdminEmail: "gadmin@example.org",
		GoogleGroupChannelTeamAdminThreshold: 30, GoogleGroupChannelSystemAdminThreshold: 100,
	}}
	p.SetAPI(api)
	return p, api
}

func stockholmLocation(t *testing.T) *time.Location {
	t.Helper()
	location, err := time.LoadLocation(scheduledmembership.TimeZone)
	if err != nil {
		t.Fatal(err)
	}
	return location
}

func TestTeamRemovalAdminOptionsRequireSystemAdmin(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	api.teamAdmins = map[string]bool{"official": true}
	api.channelMembers["official"] = &model.ChannelMember{ChannelId: "channel", UserId: "official"}
	for _, command := range []string{
		"/google group team remove @all",
		"/google group team remove group@example.org {at:2030-01-01}",
		"/google group team remove --admin",
		"/google group team remove --admin cancel " + model.NewId(),
	} {
		args := &model.CommandArgs{Command: command, UserId: "official", TeamId: "team", ChannelId: "channel", TriggerId: "trigger"}
		response, appErr := p.googleGroupTeamCommand(args)
		if appErr != nil || !strings.HasPrefix(response.Text, "Usage: `/google group team add|remove GROUP_EMAIL`") ||
			strings.Contains(response.Text, "--admin") || api.dialog.TriggerId != "" {
			t.Fatalf("%s as team admin: response=%+v err=%v", command, response, appErr)
		}
	}

	args := &model.CommandArgs{Command: "/google group team", UserId: "admin", TeamId: "team", ChannelId: "channel"}
	if response, _ := p.googleGroupTeamCommand(args); !strings.Contains(response.Text, "--admin") {
		t.Fatalf("system admin usage should mention --admin: %q", response.Text)
	}
	args.Command = "/google group team remove --admin"
	if response, _ := p.googleGroupTeamCommand(args); !strings.Contains(response.Text, "g_creationtime_after") {
		t.Fatalf("system admin help should describe options: %q", response.Text)
	}
}

func TestTeamRemovalAdminUsageSurvivesSlackLinkParsing(t *testing.T) {
	usage := teamRemovalAdminUsage()
	if parsed := model.ParseSlackLinksToMarkdown(usage); parsed != usage {
		t.Fatalf("admin usage is rewritten by Mattermost:\n%s", parsed)
	}
}

func TestTeamRemovalImmediateRemovalWithDirectMessages(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	args := &model.CommandArgs{
		Command: "/google group team remove @all {except:[u:kept,mm_createat_after:2026-08-01],dm:true,contact:@helper}",
		UserId:  "admin", TeamId: "team", ChannelId: "channel", TriggerId: "trigger",
	}
	response, appErr := p.googleGroupTeamCommand(args)
	if appErr != nil || api.dialog.TriggerId == "" {
		t.Fatalf("preview: response=%+v err=%v", response, appErr)
	}
	var plan googleGroupConfirmation
	if err := json.Unmarshal(api.kv[googleGroupConfirmationPrefix+api.dialog.Dialog.State], &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Action != "team_scheduled_remove" || plan.MemberCount != 1 || plan.ScheduledJob == nil {
		t.Fatalf("plan = %+v", plan)
	}
	if !strings.Contains(api.dialog.Dialog.IntroductionText, "@official") {
		t.Fatalf("preview should list the estimated removal: %q", api.dialog.Dialog.IntroductionText)
	}
	if len(api.teamRemoved) != 0 {
		t.Fatal("preview removed members")
	}
	if _, err := p.applyGoogleGroupConfirmation(plan); err != nil {
		t.Fatal(err)
	}

	p.runTeamRemovals(t.Context(), stockholmLocation(t), map[string]string{})
	if !slices.Equal(api.teamRemoved, []string{"official"}) {
		t.Fatalf("removed = %v, want only official (creator, contact, exemptions, and bots kept)", api.teamRemoved)
	}
	if got := api.dmRecipients("You have been removed"); !slices.Equal(got, []string{"official"}) {
		t.Fatalf("removal DMs = %v", got)
	}
	if got := api.dmRecipients("@helper"); !slices.Equal(got, []string{"official"}) {
		t.Fatalf("removal DM should name the contact: %v", got)
	}
	if len(api.dmRecipients("You will be removed")) != 0 {
		t.Fatal("immediate removal should not send warnings")
	}
	if got := api.dmRecipients("removed 1"); !slices.Equal(got, []string{"admin"}) {
		t.Fatalf("creator summary DM = %v", got)
	}
	if jobs, err := p.scheduledMembershipJobs(); err != nil || len(jobs) != 0 {
		t.Fatalf("finished job should be deleted: %+v, %v", jobs, err)
	}
}

func TestTeamRemovalPreviewChecksGoogleCreationTimes(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	listRequests := 0
	p.configuration.GoogleGroupsSyncServiceAccountKey = setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		switch {
		case request.URL.Host == "oauth2.googleapis.com":
			return http.StatusOK, `{"access_token":"token","expires_in":3600}`
		case request.URL.Path == "/admin/directory/v1/users" && request.URL.Query().Get("pageToken") == "":
			listRequests++
			return http.StatusOK, `{"users":[{"primaryEmail":"official@example.org","creationTime":"2025-01-01T00:00:00.000Z"},
				{"primaryEmail":"kept.primary@example.org","aliases":["kept@example.org"],"creationTime":"2026-09-01T00:00:00.000Z"}],"nextPageToken":"next"}`
		case request.URL.Path == "/admin/directory/v1/users" && request.URL.Query().Get("pageToken") == "next":
			listRequests++
			return http.StatusOK, `{"users":[{"primaryEmail":"student@example.org","creationTime":"2026-09-01T00:00:00.000Z"}]}`
		}
		t.Errorf("unexpected Google request %s", request.URL)
		return http.StatusNotFound, `{}`
	})
	args := &model.CommandArgs{
		Command: "/google group team remove @all {except:[g_creationtime_after:2026-08-01]}",
		UserId:  "admin", TeamId: "team", ChannelId: "channel", TriggerId: "trigger",
	}
	if response, appErr := p.googleGroupTeamCommand(args); appErr != nil || api.dialog.TriggerId == "" {
		t.Fatalf("preview: response=%+v err=%v", response, appErr)
	}
	var plan googleGroupConfirmation
	if err := json.Unmarshal(api.kv[googleGroupConfirmationPrefix+api.dialog.Dialog.State], &plan); err != nil {
		t.Fatal(err)
	}
	if plan.MemberCount != 1 || listRequests != 2 {
		t.Fatalf("member count = %d, list requests = %d", plan.MemberCount, listRequests)
	}
	intro := strings.Split(api.dialog.Dialog.IntroductionText, "\n")
	for _, want := range []string{"@official", "@kept, @student", "@helper"} {
		if !slices.Contains(intro, want) {
			t.Fatalf("preview should list %q on its own line:\n%s", want, api.dialog.Dialog.IntroductionText)
		}
	}
}

func TestTeamRemovalWarnsThenAcceptsAddedExemptions(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	location := stockholmLocation(t)
	date := time.Now().In(location).AddDate(0, 0, 3).Format("2006-01-02")
	job := scheduledmembership.Job{
		ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam, TargetID: "team",
		ChannelID: "channel", CreatedBy: "admin", CreatedAt: time.Now().UnixMilli(), Selector: scheduledmembership.SelectorAll,
		Date: date, DM: true, State: scheduledmembership.StatePending,
		Exemptions: []scheduledmembership.Item{{Kind: scheduledmembership.KindMattermostCreatedAt, Value: "2026-08-01"}},
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		t.Fatal(err)
	}
	p.runTeamRemovals(t.Context(), location, map[string]string{})
	warned := api.dmRecipients("You will be removed")
	slices.Sort(warned)
	if !slices.Equal(warned, []string{"helper", "kept", "official"}) || len(api.teamRemoved) != 0 {
		t.Fatalf("warnings = %v, removed = %v", warned, api.teamRemoved)
	}
	if got := api.dmRecipients("@admin"); len(got) != 3 {
		t.Fatalf("warnings should name the creator as contact: %v", got)
	}
	stored, err := p.loadScheduledMembershipJob(job.ID)
	if err != nil || stored.State != scheduledmembership.StateNotified {
		t.Fatalf("job after warnings = %+v, %v", stored, err)
	}

	args := &model.CommandArgs{Command: "/google group team remove --admin exclude " + job.ID + " u:kept", UserId: "admin", TeamId: "team", ChannelId: "channel"}
	if response, _ := p.googleGroupTeamCommand(args); !strings.Contains(response.Text, "@kept") {
		t.Fatalf("exclude response = %q", response.Text)
	}
	stored, _ = p.loadScheduledMembershipJob(job.ID)
	if len(stored.Exemptions) != 2 || stored.Exemptions[0].Kind != scheduledmembership.KindMattermostCreatedAt ||
		stored.Exemptions[1] != (scheduledmembership.Item{Kind: scheduledmembership.KindUser, Value: "kept", Label: "@kept"}) {
		t.Fatalf("exemptions = %+v", stored.Exemptions)
	}
}

func TestTeamRemovalFailsClosedOnGoogleErrors(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	p.configuration.GoogleGroupsSyncServiceAccountKey = setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		if request.URL.Host == "oauth2.googleapis.com" {
			return http.StatusOK, `{"access_token":"token","expires_in":3600}`
		}
		return http.StatusForbidden, `{"error":{"message":"denied"}}`
	})
	job := scheduledmembership.Job{
		ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam, TargetID: "team",
		CreatedBy: "admin", CreatedAt: time.Now().UnixMilli(), Selector: scheduledmembership.SelectorAll, State: scheduledmembership.StatePending,
		Exemptions: []scheduledmembership.Item{{Kind: scheduledmembership.KindGoogleCreationTime, Value: "2026-08-01"}},
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		t.Fatal(err)
	}
	delay := p.runTeamRemovals(t.Context(), stockholmLocation(t), map[string]string{})
	if len(api.teamRemoved) != 0 || delay > teamRemovalRetryDelay {
		t.Fatalf("removed = %v, retry delay = %s", api.teamRemoved, delay)
	}
	if _, err := p.loadScheduledMembershipJob(job.ID); err != nil {
		t.Fatalf("job should be kept for retry: %v", err)
	}
}

func TestTeamRemovalExpiresAfterGracePeriod(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	location := stockholmLocation(t)
	job := scheduledmembership.Job{
		ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam, TargetID: "team",
		CreatedBy: "admin", CreatedAt: time.Now().UnixMilli(), Selector: scheduledmembership.SelectorAll, State: scheduledmembership.StatePending,
		Date: time.Now().In(location).AddDate(0, 0, -2).Format("2006-01-02"),
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		t.Fatal(err)
	}
	p.runTeamRemovals(t.Context(), location, map[string]string{})
	if len(api.teamRemoved) != 0 {
		t.Fatalf("expired job removed %v", api.teamRemoved)
	}
	if _, err := p.loadScheduledMembershipJob(job.ID); err == nil {
		t.Fatal("expired job should be deleted")
	}
	if got := api.dmRecipients("expired"); !slices.Equal(got, []string{"admin"}) {
		t.Fatalf("creator should be told about the expiry: %v", got)
	}
}
