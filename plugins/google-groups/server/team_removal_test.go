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
		"/google group team remove @official",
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

func setupTeamRemovalExemptionGoogle(t *testing.T, p *Plugin) {
	t.Helper()
	p.configuration.GoogleGroupsSyncServiceAccountKey = setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		switch {
		case request.URL.Host == "oauth2.googleapis.com":
			return http.StatusOK, `{"access_token":"token","expires_in":3600}`
		case request.URL.Path == "/admin/directory/v1/groups/board@example.org":
			return http.StatusOK, `{"id":"board-id","email":"board@example.org"}`
		case request.URL.Path == "/admin/directory/v1/groups/board-id/members":
			if request.URL.Query().Get("includeDerivedMembership") != "true" {
				t.Error("exempt group lookup did not include nested members")
			}
			return http.StatusOK, `{"members":[{"email":"official@example.org","type":"USER"}]}`
		case request.URL.Path == "/admin/directory/v1/groups/missing@example.org":
			return http.StatusNotFound, `{}`
		case request.URL.Path == "/admin/directory/v1/groups/forbidden@example.org":
			return http.StatusOK, `{"id":"forbidden-id","email":"forbidden@example.org"}`
		case request.URL.Path == "/admin/directory/v1/groups/forbidden-id/members":
			return http.StatusForbidden, `{}`
		case request.URL.Path == "/admin/directory/v1/users/helper@example.org":
			return http.StatusOK, `{"creationTime":"2026-09-01T00:00:00Z"}`
		case request.URL.Path == "/admin/directory/v1/users/old@example.org":
			return http.StatusOK, `{"creationTime":"2025-01-01T00:00:00Z"}`
		default:
			t.Errorf("unexpected Google request: %s", request.URL)
			return http.StatusNotFound, `{}`
		}
	})
}

func TestTeamRemovalRejectsInvalidExemptions(t *testing.T) {
	for _, test := range []struct {
		name, item, want string
	}{
		{"missing group", "g:missing", "could not read Google Group"},
		{"unreadable group members", "g:forbidden", "could not read Google Group"},
		{"invalid group address", "g:bad@@example.org", "valid Google Group"},
		{"missing user", "u:@missing", "could not find an active Mattermost user"},
		{"deactivated user", "u:inactive", "could not find an active Mattermost user"},
		{"invalid Mattermost date", "mm_createat_after:2026-02-30", "YYYY-MM-DD"},
		{"invalid Google date", "g_creationtime_after:2026-02-30", "YYYY-MM-DD"},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, api := newTeamRemovalTestPlugin(t)
			setupTeamRemovalExemptionGoogle(t, p)
			api.usersByName["inactive"] = &model.User{Id: "inactive", Username: "inactive", DeleteAt: 1}
			job := scheduledmembership.Job{
				ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam,
				TargetID: "team", CreatedBy: "admin", Selector: scheduledmembership.SelectorAll,
				State:      scheduledmembership.StatePending,
				Exemptions: []scheduledmembership.Item{{Kind: scheduledmembership.KindUser, Value: "helper", Label: "@helper"}},
			}
			if err := p.saveScheduledMembershipJob(job); err != nil {
				t.Fatal(err)
			}
			commands := []string{
				"/google group team remove @all {except:[u:kept," + test.item + "]}",
				"/google group team remove --admin exclude " + job.ID + " u:kept," + test.item,
			}
			for _, command := range commands {
				args := &model.CommandArgs{Command: command, UserId: "admin", TeamId: "team", ChannelId: "channel", TriggerId: "trigger"}
				response, appErr := p.googleGroupTeamCommand(args)
				if appErr != nil || response == nil || !strings.Contains(response.Text, test.want) {
					t.Fatalf("%s: response=%+v err=%v, want %q", command, response, appErr, test.want)
				}
				if api.dialog.TriggerId != "" {
					t.Fatalf("%s opened a confirmation for invalid exemptions", command)
				}
				stored, err := p.loadScheduledMembershipJob(job.ID)
				if err != nil || !slices.Equal(stored.Exemptions, job.Exemptions) {
					t.Fatalf("%s changed exemptions: %+v, %v", command, stored.Exemptions, err)
				}
			}
		})
	}
}

func TestTeamRemovalAddedGroupAndDateExemptionsApply(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	setupTeamRemovalExemptionGoogle(t, p)
	old := &model.User{Id: "old", Username: "old", Email: "old@example.org", CreateAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()}
	api.teamUsers = append(api.teamUsers, old)
	api.usersByID[old.Id] = old
	api.usersByName[old.Username] = old
	api.teamMembers[old.Id] = &model.TeamMember{TeamId: "team", UserId: old.Id}
	job := scheduledmembership.Job{
		ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam,
		TargetID: "team", ChannelID: "channel", CreatedBy: "admin", CreatedAt: time.Now().UnixMilli(),
		Selector: scheduledmembership.SelectorAll, State: scheduledmembership.StatePending,
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		t.Fatal(err)
	}
	args := &model.CommandArgs{
		Command: "/google group team remove --admin exclude " + job.ID + " u:@Kept,u:kept g:board mm_createat_after:2026-08-01 g_creationtime_after:2026-08-01",
		UserId:  "admin", TeamId: "team", ChannelId: "channel",
	}
	response, appErr := p.googleGroupTeamCommand(args)
	if appErr != nil || response == nil || !strings.Contains(response.Text, "Updated scheduled removal") {
		t.Fatalf("adding exemptions: response=%+v err=%v", response, appErr)
	}
	stored, err := p.loadScheduledMembershipJob(job.ID)
	want := []scheduledmembership.Item{
		{Kind: scheduledmembership.KindUser, Value: "kept", Label: "@kept"},
		{Kind: scheduledmembership.KindGroup, Value: "board@example.org"},
		{Kind: scheduledmembership.KindMattermostCreatedAt, Value: "2026-08-01"},
		{Kind: scheduledmembership.KindGoogleCreationTime, Value: "2026-08-01"},
	}
	if err != nil || !slices.Equal(stored.Exemptions, want) {
		t.Fatalf("stored exemptions = %+v, err=%v, want %+v", stored.Exemptions, err, want)
	}
	p.runTeamRemovals(t.Context(), stockholmLocation(t), map[string]string{})
	if !slices.Equal(api.teamRemoved, []string{"old"}) {
		t.Fatalf("removed = %v, want only old", api.teamRemoved)
	}
	if _, err := p.loadScheduledMembershipJob(job.ID); err == nil {
		t.Fatal("completed removal should be deleted")
	}
}

func TestTeamRemovalGroupExemptionFailsClosedAfterPreview(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	groupAvailable := true
	p.configuration.GoogleGroupsSyncServiceAccountKey = setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		switch {
		case request.URL.Host == "oauth2.googleapis.com":
			return http.StatusOK, `{"access_token":"token","expires_in":3600}`
		case request.URL.Path == "/admin/directory/v1/groups/board@example.org":
			if !groupAvailable {
				return http.StatusNotFound, `{}`
			}
			return http.StatusOK, `{"id":"board-id","email":"board@example.org"}`
		case request.URL.Path == "/admin/directory/v1/groups/board-id/members":
			if request.URL.Query().Get("includeDerivedMembership") != "true" {
				t.Error("exempt group lookup did not include nested members")
			}
			return http.StatusOK, `{"members":[{"email":"official@example.org","type":"USER"}]}`
		default:
			t.Errorf("unexpected Google request: %s", request.URL)
			return http.StatusNotFound, `{}`
		}
	})
	args := &model.CommandArgs{
		Command: "/google group team remove @all {except:[g:board,u:@kept]}",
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
	want := []scheduledmembership.Item{
		{Kind: scheduledmembership.KindGroup, Value: "board@example.org"},
		{Kind: scheduledmembership.KindUser, Value: "kept", Label: "@kept"},
	}
	if plan.ScheduledJob == nil || !slices.Equal(plan.ScheduledJob.Exemptions, want) || plan.MemberCount != 2 {
		t.Fatalf("preview plan = %+v, want exemptions %+v and two removals", plan, want)
	}
	if _, err := p.applyGoogleGroupConfirmation(plan); err != nil {
		t.Fatal(err)
	}
	groupAvailable = false
	if delay := p.runTeamRemovals(t.Context(), stockholmLocation(t), map[string]string{}); len(api.teamRemoved) != 0 || delay > teamRemovalRetryDelay {
		t.Fatalf("unreadable group: removed=%v, retry delay=%s", api.teamRemoved, delay)
	}
	if _, err := p.loadScheduledMembershipJob(plan.ScheduledJob.ID); err != nil {
		t.Fatalf("job should remain for retry: %v", err)
	}
	groupAvailable = true
	p.runTeamRemovals(t.Context(), stockholmLocation(t), map[string]string{})
	slices.Sort(api.teamRemoved)
	if !slices.Equal(api.teamRemoved, []string{"helper", "student"}) {
		t.Fatalf("removed after retry = %v, want helper and student", api.teamRemoved)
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

// leavingTeamRemovalTestAPI simulates users leaving the team just before the
// worker removes them.
type leavingTeamRemovalTestAPI struct {
	*teamRemovalTestAPI
	leaves map[string]bool
}

func (a *leavingTeamRemovalTestAPI) DeleteTeamMember(_, userID, _ string) *model.AppError {
	if a.leaves[userID] {
		delete(a.teamMembers, userID)
		return testAppError(http.StatusBadRequest)
	}
	return a.teamRemovalTestAPI.DeleteTeamMember("team", userID, "")
}

func addTeamRemovalOutsider(api *teamRemovalTestAPI) {
	outsider := &model.User{Id: "outsider", Username: "outsider", Email: "outsider@example.org"}
	api.usersByID[outsider.Id] = outsider
	api.usersByName[outsider.Username] = outsider
}

func confirmationPlan(t *testing.T, api *teamRemovalTestAPI) googleGroupConfirmation {
	t.Helper()
	var plan googleGroupConfirmation
	if err := json.Unmarshal(api.kv[googleGroupConfirmationPrefix+api.dialog.Dialog.State], &plan); err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestTeamRemovalListedUsers(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	addTeamRemovalOutsider(api)
	args := &model.CommandArgs{Command: "/google group team remove @official,@nobody", UserId: "admin", TeamId: "team", ChannelId: "channel", TriggerId: "trigger"}
	if response, _ := p.googleGroupTeamCommand(args); !strings.Contains(response.Text, "@nobody") || api.dialog.TriggerId != "" {
		t.Fatalf("unknown username should be rejected: %+v", response)
	}

	args.Command = "/google group team remove @Official, @student @outsider,@admin,@bot1,@official {except:[u:student]}"
	if response, appErr := p.googleGroupTeamCommand(args); appErr != nil || api.dialog.TriggerId == "" {
		t.Fatalf("preview: response=%+v err=%v", response, appErr)
	}
	plan := confirmationPlan(t, api)
	if plan.ScheduledJob == nil || plan.ScheduledJob.Selector != scheduledmembership.SelectorUsers || len(plan.ScheduledJob.Targets) != 5 || plan.MemberCount != 1 {
		t.Fatalf("plan = %+v", plan)
	}
	intro := strings.Split(api.dialog.Dialog.IntroductionText, "\n")
	for _, want := range []string{"@official", "@student", "@outsider, @admin, @bot1"} {
		if !slices.Contains(intro, want) {
			t.Fatalf("preview should list %q on its own line:\n%s", want, api.dialog.Dialog.IntroductionText)
		}
	}
	if _, err := p.applyGoogleGroupConfirmation(plan); err != nil {
		t.Fatal(err)
	}
	p.runTeamRemovals(t.Context(), stockholmLocation(t), map[string]string{})
	if !slices.Equal(api.teamRemoved, []string{"official"}) {
		t.Fatalf("removed = %v, want only official", api.teamRemoved)
	}
}

func TestTeamRemovalSkipsUsersWhoLeftTheTeam(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	leaving := &leavingTeamRemovalTestAPI{teamRemovalTestAPI: api, leaves: map[string]bool{"kept": true}}
	p.SetAPI(leaving)
	for _, selector := range []string{scheduledmembership.SelectorAll, scheduledmembership.SelectorUsers} {
		api.teamRemoved, api.posts = nil, nil
		for _, id := range []string{"official", "kept", "student"} {
			api.teamMembers[id] = &model.TeamMember{TeamId: "team", UserId: id}
		}
		job := scheduledmembership.Job{
			ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam, TargetID: "team",
			CreatedBy: "admin", CreatedAt: time.Now().UnixMilli(), Selector: selector, State: scheduledmembership.StatePending,
			Exemptions: []scheduledmembership.Item{{Kind: scheduledmembership.KindUser, Value: "helper", Label: "@helper"}},
		}
		if selector == scheduledmembership.SelectorUsers {
			job.Targets = []scheduledmembership.Item{
				{Kind: scheduledmembership.KindUser, Value: "official", Label: "@official"},
				{Kind: scheduledmembership.KindUser, Value: "kept", Label: "@kept"},
				{Kind: scheduledmembership.KindUser, Value: "student", Label: "@student"},
			}
		}
		if err := p.saveScheduledMembershipJob(job); err != nil {
			t.Fatal(err)
		}
		// The job's candidates are snapshotted before the student leaves.
		if err := p.startTeamRemovalPhase(&job, scheduledmembership.StateApplying, ""); err != nil {
			t.Fatal(err)
		}
		delete(api.teamMembers, "student")
		reported := map[string]string{}
		p.runTeamRemovals(t.Context(), stockholmLocation(t), reported)
		if !slices.Equal(api.teamRemoved, []string{"official"}) || len(reported) != 0 {
			t.Fatalf("%s: removed = %v, reported = %v", selector, api.teamRemoved, reported)
		}
		if got := api.dmRecipients("failed operations 0"); !slices.Equal(got, []string{"admin"}) {
			t.Fatalf("%s: users who left should not count as failures: %v", selector, got)
		}
	}
}

func TestTeamRemovalIncludeAddsListedUsers(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	addTeamRemovalOutsider(api)
	location := stockholmLocation(t)
	job := scheduledmembership.Job{
		ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam, TargetID: "team",
		ChannelID: "channel", CreatedBy: "admin", CreatedAt: time.Now().UnixMilli(), Selector: scheduledmembership.SelectorUsers,
		Date: time.Now().In(location).AddDate(0, 0, 30).Format("2006-01-02"), DM: true, State: scheduledmembership.StatePending,
		Targets: []scheduledmembership.Item{{Kind: scheduledmembership.KindUser, Value: "official", Label: "@official"}},
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		t.Fatal(err)
	}
	args := &model.CommandArgs{UserId: "admin", TeamId: "team", ChannelId: "channel", TriggerId: "trigger"}
	args.Command = "/google group team remove --admin include " + job.ID + " @official"
	if response, _ := p.googleGroupTeamCommand(args); !strings.Contains(response.Text, "already part") || api.dialog.TriggerId != "" {
		t.Fatalf("already listed: %+v", response)
	}
	args.Command = "/google group team remove --admin include " + job.ID + " @nobody"
	if response, _ := p.googleGroupTeamCommand(args); !strings.Contains(response.Text, "@nobody") || api.dialog.TriggerId != "" {
		t.Fatalf("unknown username: %+v", response)
	}
	args.Command = "/google group team remove --admin include " + job.ID + " @Student, @official @outsider"
	if response, appErr := p.googleGroupTeamCommand(args); appErr != nil || api.dialog.TriggerId == "" {
		t.Fatalf("include preview: response=%+v err=%v", response, appErr)
	}
	intro := strings.Split(api.dialog.Dialog.IntroductionText, "\n")
	if !slices.Contains(intro, "@student") || !slices.Contains(intro, "@outsider") || slices.Contains(intro, "@official") {
		t.Fatalf("preview should list only added users:\n%s", api.dialog.Dialog.IntroductionText)
	}
	plan := confirmationPlan(t, api)
	if _, err := p.applyGoogleGroupConfirmation(plan); err != nil {
		t.Fatal(err)
	}
	stored, err := p.loadScheduledMembershipJob(job.ID)
	want := []scheduledmembership.Item{
		{Kind: scheduledmembership.KindUser, Value: "official", Label: "@official"},
		{Kind: scheduledmembership.KindUser, Value: "student", Label: "@student"},
		{Kind: scheduledmembership.KindUser, Value: "outsider", Label: "@outsider"},
	}
	if err != nil || !slices.Equal(stored.Targets, want) {
		t.Fatalf("targets = %+v, %v", stored.Targets, err)
	}

	// A confirmation opened before warnings started must not add users afterwards.
	api.dialog = model.OpenDialogRequest{}
	args.Command = "/google group team remove --admin include " + job.ID + " @kept"
	if response, _ := p.googleGroupTeamCommand(args); api.dialog.TriggerId == "" {
		t.Fatalf("include preview: %+v", response)
	}
	plan = confirmationPlan(t, api)
	stored.State = scheduledmembership.StateNotified
	if err := p.saveScheduledMembershipJob(stored); err != nil {
		t.Fatal(err)
	}
	if _, err := p.applyGoogleGroupConfirmation(plan); err == nil || !strings.Contains(err.Error(), "already started") {
		t.Fatalf("include after warnings: %v", err)
	}
	api.dialog = model.OpenDialogRequest{}
	if response, _ := p.googleGroupTeamCommand(args); !strings.Contains(response.Text, "already started") || api.dialog.TriggerId != "" {
		t.Fatalf("include command after warnings: %+v", response)
	}

	other := job
	other.ID, other.Selector, other.Targets = model.NewId(), scheduledmembership.SelectorAll, nil
	if err := p.saveScheduledMembershipJob(other); err != nil {
		t.Fatal(err)
	}
	args.Command = "/google group team remove --admin include " + other.ID + " @kept"
	if response, _ := p.googleGroupTeamCommand(args); !strings.Contains(response.Text, "listed users") || api.dialog.TriggerId != "" {
		t.Fatalf("include on @all removal: %+v", response)
	}
}

func TestTeamRemovalWaitsForAllowedMissingGroup(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	groupExists := false
	p.configuration.GoogleGroupsSyncServiceAccountKey = setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		switch {
		case request.URL.Host == "oauth2.googleapis.com":
			return http.StatusOK, `{"access_token":"token","expires_in":3600}`
		case request.URL.Path == "/admin/directory/v1/groups/future@example.org":
			if !groupExists {
				return http.StatusNotFound, `{}`
			}
			return http.StatusOK, `{"id":"future-id","email":"future@example.org"}`
		case request.URL.Path == "/admin/directory/v1/groups/future-id/members":
			return http.StatusOK, `{"members":[{"email":"official@example.org","type":"USER"}]}`
		default:
			t.Errorf("unexpected Google request: %s", request.URL)
			return http.StatusNotFound, `{}`
		}
	})
	command := func(text string) {
		api.dialog.TriggerId = ""
		args := &model.CommandArgs{Command: text, UserId: "admin", TeamId: "team", ChannelId: "channel", TriggerId: "trigger"}
		if response, appErr := p.googleGroupTeamCommand(args); appErr != nil || (response != nil && response.Text != "" && api.dialog.TriggerId == "") {
			t.Fatalf("%s: response=%+v err=%v", text, response, appErr)
		}
	}
	args := &model.CommandArgs{Command: "/google group team remove @all {except:[g:future]}", UserId: "admin", TeamId: "team", ChannelId: "channel", TriggerId: "trigger"}
	if response, _ := p.googleGroupTeamCommand(args); api.dialog.TriggerId != "" || response == nil || !strings.Contains(response.Text, "future@example.org") {
		t.Fatalf("missing group without allow_missing must be rejected: %+v", response)
	}
	command("/google group team remove @all {except:[g:future],allow_missing:[future]}")
	var plan googleGroupConfirmation
	if err := json.Unmarshal(api.kv[googleGroupConfirmationPrefix+api.dialog.Dialog.State], &plan); err != nil {
		t.Fatal(err)
	}
	if plan.ScheduledJob == nil || len(plan.ScheduledJob.Exemptions) != 1 || !plan.ScheduledJob.Exemptions[0].AllowMissing {
		t.Fatalf("plan = %+v", plan)
	}
	if _, err := p.applyGoogleGroupConfirmation(plan); err != nil {
		t.Fatal(err)
	}
	p.runTeamRemovals(t.Context(), stockholmLocation(t), map[string]string{})
	stored, err := p.loadScheduledMembershipJob(plan.ScheduledJob.ID)
	if len(api.teamRemoved) != 0 || err != nil || stored.State != scheduledmembership.StatePending {
		t.Fatalf("missing group: removed=%v job=%+v err=%v", api.teamRemoved, stored, err)
	}
	groupExists = true
	p.runTeamRemovals(t.Context(), stockholmLocation(t), map[string]string{})
	if slices.Contains(api.teamRemoved, "official") || len(api.teamRemoved) == 0 {
		t.Fatalf("removed = %v, want others than the exempt member", api.teamRemoved)
	}
}

func TestTeamRemovalReportsMissingExemptGroupBeforeWarningsAndBlocksThem(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	p.configuration.ErrorChannelID = "errors"
	p.configuration.GoogleGroupsSyncServiceAccountKey = setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		if request.URL.Host == "oauth2.googleapis.com" {
			return http.StatusOK, `{"access_token":"token","expires_in":3600}`
		}
		return http.StatusNotFound, `{}`
	})
	location := stockholmLocation(t)
	date := time.Now().In(location).AddDate(0, 0, 3).Format("2006-01-02")
	job := scheduledmembership.Job{
		ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam, TargetID: "team",
		ChannelID: "channel", CreatedBy: "admin", CreatedAt: time.Now().UnixMilli(), Selector: scheduledmembership.SelectorAll,
		Date: date, DM: true, State: scheduledmembership.StatePending,
		Exemptions: []scheduledmembership.Item{{Kind: scheduledmembership.KindGroup, Value: "future@example.org", AllowMissing: true}},
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		t.Fatal(err)
	}
	groupExists := false
	p.configuration.GoogleGroupsSyncServiceAccountKey = setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		switch {
		case request.URL.Host == "oauth2.googleapis.com":
			return http.StatusOK, `{"access_token":"token","expires_in":3600}`
		case !groupExists:
			return http.StatusNotFound, `{}`
		case request.URL.Path == "/admin/directory/v1/groups/future@example.org":
			return http.StatusOK, `{"id":"future-id","email":"future@example.org"}`
		default:
			return http.StatusOK, `{"members":[]}`
		}
	})
	p.runTeamRemovals(t.Context(), location, map[string]string{})
	reports := 0
	for _, post := range api.posts {
		if post.ChannelId == "errors" && strings.Contains(post.Message, "future@example.org") {
			reports++
		}
	}
	stored, err := p.loadScheduledMembershipJob(job.ID)
	if err != nil || reports != 2 || !stored.MissingGroupsChecked || stored.WarningRetryAt == 0 || stored.State != scheduledmembership.StatePending || len(api.dmRecipients("You will be removed")) != 0 {
		t.Fatalf("reports=%d job=%+v err=%v; want early report, postponed warnings, and no DMs", reports, stored, err)
	}
	groupExists = true
	p.runTeamRemovals(t.Context(), location, map[string]string{})
	if len(api.dmRecipients("You will be removed")) != 0 {
		t.Fatal("warnings must wait for the retry time even though the group exists")
	}
	stored.WarningRetryAt = time.Now().Add(-time.Minute).UnixMilli()
	if err := p.saveScheduledMembershipJob(stored); err != nil {
		t.Fatal(err)
	}
	p.runTeamRemovals(t.Context(), location, map[string]string{})
	if len(api.dmRecipients("You will be removed")) == 0 {
		t.Fatal("warnings must go out once the group exists")
	}
	if stored, err := p.loadScheduledMembershipJob(job.ID); err != nil || stored.MissingGroupsReported {
		t.Fatalf("recovery should clear the missing-group report flag: %+v, %v", stored, err)
	}
}

func TestTeamRemovalFailsWhenMissingGroupPersistsAtWarningRetry(t *testing.T) {
	p, api := newTeamRemovalTestPlugin(t)
	p.configuration.GoogleGroupsSyncServiceAccountKey = setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		if request.URL.Host == "oauth2.googleapis.com" {
			return http.StatusOK, `{"access_token":"token","expires_in":3600}`
		}
		return http.StatusNotFound, `{}`
	})
	location := stockholmLocation(t)
	job := scheduledmembership.Job{
		ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam, TargetID: "team",
		ChannelID: "channel", CreatedBy: "admin", CreatedAt: time.Now().UnixMilli(), Selector: scheduledmembership.SelectorAll,
		Date: time.Now().In(location).AddDate(0, 0, 3).Format("2006-01-02"), DM: true, State: scheduledmembership.StatePending,
		MissingGroupsChecked: true,
		Exemptions:           []scheduledmembership.Item{{Kind: scheduledmembership.KindGroup, Value: "future@example.org", AllowMissing: true}},
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		t.Fatal(err)
	}
	p.runTeamRemovals(t.Context(), location, map[string]string{})
	stored, err := p.loadScheduledMembershipJob(job.ID)
	if err != nil || stored.WarningRetryAt == 0 {
		t.Fatalf("first failure should postpone warnings: %+v, %v", stored, err)
	}
	stored.WarningRetryAt = time.Now().Add(-time.Minute).UnixMilli()
	if err := p.saveScheduledMembershipJob(stored); err != nil {
		t.Fatal(err)
	}
	p.runTeamRemovals(t.Context(), location, map[string]string{})
	if _, err := p.loadScheduledMembershipJob(job.ID); err == nil {
		t.Fatal("the removal should fail entirely after the retry")
	}
	if len(api.teamRemoved) != 0 || len(api.dmRecipients("You will be removed")) != 0 || len(api.dmRecipients("failed")) != 1 {
		t.Fatalf("removed=%v; nobody may be warned or removed, and the creator is told", api.teamRemoved)
	}
}
