package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

type usergroupSyncTestAPI struct {
	*googleGroupSyncTestAPI
	members           []*model.User
	added             []string
	removed           []string
	lookupFail        bool
	listFail          bool
	addFail           bool
	posts             map[string]*model.Post
	creates           int
	updates           int
	postFail          bool
	createFail        bool
	updateFail        bool
	deleteFail        bool
	failSaveKey       string
	failAlertSaveOnce bool
	failAfterAlert    bool
	onListMembers     func()
}

type usergroupWorkerTestAPI struct {
	*usergroupSyncTestAPI
	attempts chan struct{}
}

type usergroupReportWorkerTestAPI struct {
	*categoryTestAPI
	reports chan struct{}
}

type usergroupReportReloadTestAPI struct {
	*usergroupSyncTestAPI
	onReportRead func()
}

func (a *usergroupReportReloadTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	if strings.HasPrefix(key, usergroupReportKeyPrefix) && a.onReportRead != nil {
		a.onReportRead()
	}
	return a.usergroupSyncTestAPI.KVGet(key)
}

func (a *usergroupReportWorkerTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	if strings.HasPrefix(key, usergroupReportKeyPrefix) {
		a.reports <- struct{}{}
	}
	return a.categoryTestAPI.KVGet(key)
}

func (a *usergroupWorkerTestAPI) GetGroupByName(string) (*model.Group, *model.AppError) {
	a.attempts <- struct{}{}
	return nil, testAppError(http.StatusInternalServerError)
}

func TestGoogleUsergroupDailySchedule(t *testing.T) {
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{"before", time.Date(2026, 1, 2, 16, 22, 59, 0, time.UTC), time.Date(2026, 1, 2, 16, 23, 0, 0, time.UTC)},
		{"at deadline", time.Date(2026, 1, 2, 16, 23, 0, 0, time.UTC), time.Date(2026, 1, 3, 16, 23, 0, 0, time.UTC)},
		{"spring DST", time.Date(2026, 3, 28, 16, 23, 0, 0, time.UTC), time.Date(2026, 3, 29, 15, 23, 0, 0, time.UTC)},
		{"autumn DST", time.Date(2026, 10, 24, 15, 23, 0, 0, time.UTC), time.Date(2026, 10, 25, 16, 23, 0, 0, time.UTC)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := nextGoogleUsergroupSyncRun(tc.now, location); !got.Equal(tc.want) {
				t.Fatalf("next run = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGoogleUsergroupWorkerStartupAndConfiguration(t *testing.T) {
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		t.Fatal(err)
	}
	api := &usergroupWorkerTestAPI{
		usergroupSyncTestAPI: &usergroupSyncTestAPI{googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
			categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}},
		}},
		attempts: make(chan struct{}, 2),
	}
	config := &configuration{GroupManagementEnabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true,
		GoogleGroupsSyncDomain: "fysiksektionen.se", GoogleGroupsSyncAdminEmail: "admin@fysiksektionen.se",
		GoogleGroupsUsergroupSyncs: []googleUsergroupSync{{Usergroup: "@target", GroupEmail: "team@fysiksektionen.se"}},
	}
	p := &Plugin{configuration: config, googleUsergroupSyncWake: make(chan struct{}, 1)}
	p.SetAPI(api)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.runGoogleUsergroupSyncWorker(ctx, p.googleUsergroupSyncWake, location, nextGoogleUsergroupSyncRun(time.Now(), location))
	}()
	defer func() {
		cancel()
		<-done
	}()
	waitAttempt := func() {
		t.Helper()
		select {
		case <-api.attempts:
		case <-time.After(3 * time.Second):
			t.Fatal("worker did not attempt usergroup sync")
		}
	}
	waitAttempt()
	unrelated := config.Clone()
	unrelated.GoogleGroupChannelTeamAdminThreshold++
	p.setConfiguration(unrelated)
	select {
	case <-api.attempts:
		t.Fatal("unrelated configuration change triggered usergroup sync")
	case <-time.After(150 * time.Millisecond):
	}
	changed := unrelated.Clone()
	changed.GoogleGroupsSyncAdminEmail = "other@fysiksektionen.se"
	p.setConfiguration(changed)
	waitAttempt()
}

func TestGoogleUsergroupSyncSettingsEmptySlices(t *testing.T) {
	initial := &configuration{UsergroupSyncEnabled: true}
	p := &Plugin{configuration: initial}
	snapshot := p.getUsergroupSyncConfiguration()
	reloaded := initial.Clone()
	reloaded.GoogleGroupsUsergroupSyncs = []googleUsergroupSync{}
	p.setConfiguration(reloaded)
	if !p.usergroupSyncConfigurationCurrent(snapshot) {
		t.Fatal("empty sync list invalidated an unchanged configuration")
	}

	initial = &configuration{UsergroupSyncEnabled: true, GoogleGroupsUsergroupSyncs: []googleUsergroupSync{
		{Usergroup: "@target", GroupEmail: "team@fysiksektionen.se"},
	}}
	p.setConfiguration(initial)
	snapshot = p.getUsergroupSyncConfiguration()
	reloaded = initial.Clone()
	reloaded.GoogleGroupsUsergroupSyncs[0].ExcludedUsers = []string{}
	p.setConfiguration(reloaded)
	if !p.usergroupSyncConfigurationCurrent(snapshot) {
		t.Fatal("empty exclusions invalidated an unchanged configuration")
	}
}

func TestGoogleUsergroupWorkerRunsDailyDeadline(t *testing.T) {
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		t.Fatal(err)
	}
	api := &usergroupReportWorkerTestAPI{
		categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}},
		reports:         make(chan struct{}, 2),
	}
	config := &configuration{GroupManagementEnabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true, GoogleGroupsUsergroupSyncReportOnly: true, GoogleGroupsUsergroupSyncReportChannelID: model.NewId()}
	p := &Plugin{configuration: config}
	p.SetAPI(api)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	deadline := time.Now().In(location).Add(250 * time.Millisecond)
	go func() {
		defer close(done)
		p.runGoogleUsergroupSyncWorker(ctx, make(chan struct{}), location, deadline)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-api.reports:
		case <-time.After(3 * time.Second):
			t.Fatal("startup or daily sync did not run")
		}
	}
	cancel()
	<-done
	if got := string(api.kv[usergroupDailySyncDateKey]); got != deadline.Format("2006-01-02") {
		t.Fatalf("daily date = %q", got)
	}
}

func (a *usergroupSyncTestAPI) GetGroupByName(name string) (*model.Group, *model.AppError) {
	if name != "target" && name != "target2" {
		return nil, testAppError(http.StatusNotFound)
	}
	return &model.Group{Id: name}, nil
}

func (a *usergroupSyncTestAPI) GetUserByEmail(email string) (*model.User, *model.AppError) {
	if a.lookupFail {
		return nil, testAppError(http.StatusInternalServerError)
	}
	return a.googleGroupSyncTestAPI.GetUserByEmail(email)
}

func (a *usergroupSyncTestAPI) GetGroupMemberUsers(_ string, page, perPage int) ([]*model.User, *model.AppError) {
	if a.onListMembers != nil {
		a.onListMembers()
	}
	if a.listFail {
		return nil, testAppError(http.StatusInternalServerError)
	}
	start := page * perPage
	if start >= len(a.members) {
		return nil, nil
	}
	end := start + perPage
	if end > len(a.members) {
		end = len(a.members)
	}
	return a.members[start:end], nil
}

func (a *usergroupSyncTestAPI) UpsertGroupMember(_, userID string) (*model.GroupMember, *model.AppError) {
	if a.addFail {
		return nil, testAppError(http.StatusInternalServerError)
	}
	a.added = append(a.added, userID)
	return &model.GroupMember{}, nil
}

func (a *usergroupSyncTestAPI) DeleteGroupMember(_, userID string) (*model.GroupMember, *model.AppError) {
	a.removed = append(a.removed, userID)
	return &model.GroupMember{}, nil
}

func (a *usergroupSyncTestAPI) GetPost(id string) (*model.Post, *model.AppError) {
	if a.postFail {
		return nil, testAppError(http.StatusInternalServerError)
	}
	post := a.posts[id]
	if post == nil || post.DeleteAt != 0 {
		return nil, testAppError(http.StatusNotFound)
	}
	return post.Clone(), nil
}

func (a *usergroupSyncTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	if a.postFail || a.createFail {
		return nil, testAppError(http.StatusInternalServerError)
	}
	a.creates++
	copy := post.Clone()
	copy.Id = fmt.Sprintf("post-%d", a.creates)
	a.posts[copy.Id] = copy
	if a.failAfterAlert && strings.Contains(post.Message, "@channel") {
		a.failAfterAlert = false
		a.failAlertSaveOnce = true
	}
	return copy.Clone(), nil
}

func (a *usergroupSyncTestAPI) UpdatePost(post *model.Post) (*model.Post, *model.AppError) {
	if a.postFail || a.updateFail {
		return nil, testAppError(http.StatusInternalServerError)
	}
	a.updates++
	copy := post.Clone()
	a.posts[post.Id] = copy
	return copy.Clone(), nil
}

func (a *usergroupSyncTestAPI) DeletePost(id string) *model.AppError {
	if a.deleteFail {
		return testAppError(http.StatusInternalServerError)
	}
	delete(a.posts, id)
	return nil
}

func (a *usergroupSyncTestAPI) KVSet(key string, value []byte) *model.AppError {
	if strings.HasPrefix(key, usergroupAlertKeyPrefix) && a.failAlertSaveOnce {
		a.failAlertSaveOnce = false
		return testAppError(http.StatusInternalServerError)
	}
	if key == a.failSaveKey {
		return testAppError(http.StatusInternalServerError)
	}
	return a.categoryTestAPI.KVSet(key, value)
}

func TestGoogleUsergroupReportConfiguration(t *testing.T) {
	p, api := newDefaultChannelTestPlugin(t)
	api.settings["GoogleGroupsUsergroupSyncReportOnly"] = true
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("accepted missing report channel")
	}
	api.settings["GoogleGroupsUsergroupSyncReportChannelID"] = model.NewId()
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
}

func TestGoogleUsergroupReportSaveFailure(t *testing.T) {
	api := &usergroupSyncTestAPI{
		googleGroupSyncTestAPI: &googleGroupSyncTestAPI{categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}, failSave: true}},
		posts:                  map[string]*model.Post{},
	}
	config := &configuration{GroupManagementEnabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true, GoogleGroupsUsergroupSyncReportChannelID: model.NewId()}
	p := &Plugin{configuration: config, pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	changes := []usergroupChanges{{usergroup: "@target", add: []*model.User{{Id: "user", Username: "user"}}}}
	if err := p.updateUsergroupReport(context.Background(), p.getUsergroupSyncConfiguration(), changes); err == nil || len(api.posts) != 0 {
		t.Fatalf("unsaved report was not removed: err=%v posts=%v", err, api.posts)
	}
	api.failSave = false
	api.failSaveKey = usergroupReportKeyPrefix + config.GoogleGroupsUsergroupSyncReportChannelID
	if err := p.updateUsergroupReport(context.Background(), p.getUsergroupSyncConfiguration(), changes); err == nil || len(api.posts) != 0 {
		t.Fatalf("unsaved report was not removed: err=%v posts=%v", err, api.posts)
	}
	api.failSaveKey = ""
	if err := p.updateUsergroupReport(context.Background(), p.getUsergroupSyncConfiguration(), changes); err != nil || len(api.posts) != 2 {
		t.Fatalf("retry failed: err=%v posts=%v", err, api.posts)
	}
}

func TestGoogleUsergroupReportConfigurationReloadDuringUpdate(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed=%t", changed), func(t *testing.T) {
			config := &configuration{UsergroupSyncEnabled: true, GoogleGroupsUsergroupSyncReportChannelID: model.NewId()}
			api := &usergroupReportReloadTestAPI{usergroupSyncTestAPI: &usergroupSyncTestAPI{
				googleGroupSyncTestAPI: &googleGroupSyncTestAPI{categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}}},
				posts:                  map[string]*model.Post{},
			}}
			p := &Plugin{configuration: config, pluginBot: model.Bot{UserId: "bot"}}
			p.SetAPI(api)
			api.onReportRead = func() {
				api.onReportRead = nil
				next := config.Clone()
				if changed {
					next.UsergroupSyncEnabled = false
				}
				p.setConfiguration(next)
			}
			changes := []usergroupChanges{{usergroup: "@target", add: []*model.User{{Id: "user", Username: "user"}}}}
			err := p.updateUsergroupReport(context.Background(), p.getUsergroupSyncConfiguration(), changes)
			if changed {
				if err == nil || len(api.posts) != 0 {
					t.Fatalf("changed configuration: err=%v posts=%v", err, api.posts)
				}
			} else if err != nil || len(api.posts) != 2 {
				t.Fatalf("unchanged configuration: err=%v posts=%v", err, api.posts)
			}
		})
	}
}

func TestValidateGoogleUsergroupSyncs(t *testing.T) {
	valid := googleUsergroupSync{Usergroup: "@target", GroupEmail: "group@fysiksektionen.se", ExcludedUsers: []string{model.NewId()}}
	for _, tc := range []struct {
		name  string
		syncs []googleUsergroupSync
		valid bool
	}{
		{"valid", []googleUsergroupSync{valid}, true},
		{"duplicate", []googleUsergroupSync{valid, valid}, false},
		{"missing mention", []googleUsergroupSync{{Usergroup: "target", GroupEmail: valid.GroupEmail}}, false},
		{"bad domain", []googleUsergroupSync{{Usergroup: "@target", GroupEmail: "group@example.org"}}, false},
		{"missing domain", []googleUsergroupSync{{Usergroup: "@target", GroupEmail: "group"}}, false},
		{"invalid user ID", []googleUsergroupSync{{Usergroup: "@target", GroupEmail: valid.GroupEmail, ExcludedUsers: []string{"bad"}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateGoogleUsergroupSyncs(tc.syncs); (err == nil) != tc.valid {
				t.Fatalf("validation error = %v", err)
			}
		})
	}
}

func TestGoogleUsergroupSyncErrorsIdentifyEachConfigurationEntry(t *testing.T) {
	key := setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		if request.URL.Host == "oauth2.googleapis.com" {
			return http.StatusOK, `{"access_token":"token"}`
		}
		return http.StatusNotFound, `{"error":"secret response"}`
	})
	config := &configuration{UsergroupSyncEnabled: true,
		GoogleGroupsSyncDomain: "fysiksektionen.se", GoogleGroupsSyncAdminEmail: "admin@fysiksektionen.se",
		GoogleGroupsSyncServiceAccountKey: key, ErrorChannelID: model.NewId(),
		GoogleGroupsUsergroupSyncs: []googleUsergroupSync{
			{Usergroup: "@target", GroupEmail: "first@fysiksektionen.se"},
			{Usergroup: "@target2", GroupEmail: "second@fysiksektionen.se"},
		},
	}
	api := &usergroupSyncTestAPI{
		googleGroupSyncTestAPI: &googleGroupSyncTestAPI{categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}}},
		posts:                  map[string]*model.Post{},
	}
	p := &Plugin{configuration: config, pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	if err := p.runGoogleUsergroupSyncs(context.Background()); err == nil {
		t.Fatal("expected sync failure")
	}
	if len(api.posts) != 2 {
		t.Fatalf("got %d error posts, want 2", len(api.posts))
	}
	for i, sync := range config.GoogleGroupsUsergroupSyncs {
		post := api.posts[fmt.Sprintf("post-%d", i+1)]
		if post == nil {
			t.Fatalf("missing error post for entry %d", i+1)
		}
		for _, want := range []string{fmt.Sprintf("entry: %d", i+1), sync.Usergroup, sync.GroupEmail, "Google API HTTP 404"} {
			if !strings.Contains(post.Message, want) {
				t.Errorf("entry %d: missing %q in %q", i+1, want, post.Message)
			}
		}
		if strings.Contains(post.Message, "secret response") {
			t.Errorf("entry %d: raw Google response leaked", i+1)
		}
	}
}

func TestGoogleUsergroupReport(t *testing.T) {
	googleFailure := false
	key := setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		switch {
		case request.URL.Host == "oauth2.googleapis.com":
			return http.StatusOK, `{"access_token":"token"}`
		case request.URL.Path == "/admin/directory/v1/groups/team@fysiksektionen.se":
			return http.StatusOK, `{"id":"google","email":"team@fysiksektionen.se"}`
		case request.URL.Path == "/admin/directory/v1/groups/google/members":
			if googleFailure {
				return http.StatusForbidden, `{}`
			}
			return http.StatusOK, `{"members":[{"email":"z@fysiksektionen.se","type":"USER"},{"email":"a@fysiksektionen.se","type":"USER"}]}`
		default:
			t.Fatalf("unexpected request %s", request.URL)
			return http.StatusNotFound, `{}`
		}
	})
	channelID := model.NewId()
	config := &configuration{GroupManagementEnabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true,
		GoogleGroupsSyncDomain: "fysiksektionen.se", GoogleGroupsSyncAdminEmail: "admin@fysiksektionen.se",
		GoogleGroupsSyncServiceAccountKey: key, GoogleGroupsUsergroupSyncReportOnly: true,
		GoogleGroupsUsergroupSyncReportChannelID: channelID,
		GoogleGroupsUsergroupSyncs: []googleUsergroupSync{
			{Usergroup: "@target2", GroupEmail: "team@fysiksektionen.se"},
			{Usergroup: "@target", GroupEmail: "team@fysiksektionen.se"},
		},
	}
	api := &usergroupSyncTestAPI{
		googleGroupSyncTestAPI: &googleGroupSyncTestAPI{categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}}, systemAdmins: map[string]bool{"system": true}, users: map[string]*model.User{
			"z@fysiksektionen.se": {Id: "z", Username: "z"},
			"a@fysiksektionen.se": {Id: "a", Username: "a"},
		}},
		members: []*model.User{{Id: "old", Username: "old"}},
		posts:   map[string]*model.Post{},
	}
	p := &Plugin{configuration: config, pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	run := func() error { return p.runGoogleUsergroupSyncs(context.Background()) }
	if err := run(); err != nil {
		t.Fatal(err)
	}
	post := api.posts["post-1"]
	if post == nil || post.ChannelId != channelID || post.UserId != "bot" || post.Message == "" ||
		len(api.added)+len(api.removed) != 0 {
		t.Fatalf("unexpected report: %+v, added=%v removed=%v", post, api.added, api.removed)
	}
	for _, value := range []string{"@target", "@target2", "@a", "@z", "@old"} {
		if !strings.Contains(post.Message, value) {
			t.Errorf("report omitted %q: %s", value, post.Message)
		}
	}
	if strings.Contains(post.Message, "@channel") || api.posts["post-2"] == nil || !strings.Contains(api.posts["post-2"].Message, "@channel") {
		t.Fatalf("expected a separate channel alert: posts=%+v", api.posts)
	}
	if err := run(); err != nil || api.creates != 2 || api.updates != 0 {
		t.Fatalf("unchanged report: err=%v creates=%d updates=%d", err, api.creates, api.updates)
	}
	api.members = []*model.User{{Id: "a", Username: "a"}, {Id: "old", Username: "old"}}
	r := httptest.NewRequest(http.MethodPost, "/google-groups/usergroup-syncs/run", nil)
	r.Header.Set("Mattermost-User-Id", "system")
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	if w.Code != http.StatusOK || api.updates != 1 || api.creates != 3 || api.posts["post-2"] != nil || api.posts["post-3"] == nil ||
		!strings.Contains(api.posts["post-1"].Message, "@z") || !strings.Contains(api.posts["post-1"].Message, "@old") ||
		strings.Contains(api.posts["post-1"].Message, "@a") || len(api.added)+len(api.removed) != 0 {
		t.Fatalf("manual report update: status=%d body=%s post=%+v", w.Code, w.Body, api.posts["post-1"])
	}
	googleFailure = true
	if err := run(); err == nil || api.updates != 1 || api.creates != 3 || api.posts["post-3"] == nil {
		t.Fatalf("failed sync changed report: err=%v updates=%d", err, api.updates)
	}
	googleFailure = false
	api.members = []*model.User{{Id: "a", Username: "a"}, {Id: "z", Username: "z"}}
	if err := run(); err != nil || api.updates != 2 || api.posts["post-1"].Message != "No User Groups need updating." || api.posts["post-3"] != nil {
		t.Fatalf("cleared report: err=%v post=%+v updates=%d", err, api.posts["post-1"], api.updates)
	}
	if err := run(); err != nil || api.updates != 2 {
		t.Fatalf("unchanged clear report: err=%v updates=%d", err, api.updates)
	}
	api.members = nil
	api.posts["post-1"].DeleteAt = 1
	if err := run(); err != nil || api.creates != 5 || api.posts["post-4"] == nil || api.posts["post-5"] == nil {
		t.Fatalf("deleted report not recreated: err=%v creates=%d", err, api.creates)
	}
	api.postFail = true
	if err := run(); err == nil {
		t.Fatal("expected error reading report")
	}
	api.postFail = false
	emptyConfig := config.Clone()
	emptyConfig.GoogleGroupsUsergroupSyncs = nil
	p.setConfiguration(emptyConfig)
	if err := run(); err != nil || api.posts["post-4"].Message != "No User Groups need updating." || api.posts["post-5"] != nil {
		t.Fatalf("empty configuration did not clear report: err=%v post=%+v", err, api.posts["post-4"])
	}
	otherConfig := emptyConfig.Clone()
	otherConfig.GoogleGroupsUsergroupSyncReportChannelID = model.NewId()
	p.setConfiguration(otherConfig)
	if err := run(); err != nil || api.creates != 5 {
		t.Fatalf("empty report was created: err=%v creates=%d", err, api.creates)
	}
}

func TestGoogleUsergroupAlertRecovery(t *testing.T) {
	api := &usergroupSyncTestAPI{
		googleGroupSyncTestAPI: &googleGroupSyncTestAPI{categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}}},
		posts:                  map[string]*model.Post{},
	}
	config := &configuration{GoogleGroupsUsergroupSyncReportChannelID: model.NewId()}
	p := &Plugin{configuration: config, pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	changes := []usergroupChanges{{usergroup: "@target", add: []*model.User{{Id: "a", Username: "a"}}}}
	run := func() error {
		return p.updateUsergroupReport(context.Background(), p.getUsergroupSyncConfiguration(), changes)
	}

	api.createFail = true
	if err := run(); err == nil {
		t.Fatal("expected report creation failure")
	}
	api.createFail = false
	if err := run(); err != nil || api.creates != 2 {
		t.Fatalf("report creation retry: err=%v creates=%d", err, api.creates)
	}

	changes[0].add = append(changes[0].add, &model.User{Id: "b", Username: "b"})
	api.updateFail = true
	if err := run(); err == nil || api.creates != 2 {
		t.Fatalf("expected report update failure: err=%v creates=%d", err, api.creates)
	}
	api.updateFail = false
	api.createFail = true
	if err := run(); err == nil || api.updates != 1 {
		t.Fatalf("expected alert creation failure after report update: err=%v updates=%d", err, api.updates)
	}
	api.createFail = false
	api.failAfterAlert = true
	if err := run(); err == nil || api.posts["post-3"] != nil {
		t.Fatalf("unsaved alert was not removed: err=%v posts=%v", err, api.posts)
	}
	api.deleteFail = true
	if err := run(); err == nil || api.posts["post-2"] == nil || api.posts["post-4"] == nil {
		t.Fatalf("expected replacement cleanup failure: err=%v posts=%v", err, api.posts)
	}
	api.deleteFail = false
	if err := run(); err != nil || api.creates != 4 || api.posts["post-2"] != nil || api.posts["post-4"] == nil {
		t.Fatalf("replacement retry duplicated or lost alert: err=%v posts=%v", err, api.posts)
	}
	changes = nil
	api.deleteFail = true
	if err := run(); err == nil {
		t.Fatal("expected alert deletion failure")
	}
	api.deleteFail = false
	if err := run(); err != nil || api.posts["post-4"] != nil || api.creates != 4 {
		t.Fatalf("resolution retry: err=%v posts=%v", err, api.posts)
	}
}

func TestGoogleUsergroupAlertLegacyAndOwnership(t *testing.T) {
	api := &usergroupSyncTestAPI{
		googleGroupSyncTestAPI: &googleGroupSyncTestAPI{categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}}},
		posts:                  map[string]*model.Post{},
	}
	config := &configuration{GoogleGroupsUsergroupSyncReportChannelID: model.NewId()}
	p := &Plugin{configuration: config, pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	changes := []usergroupChanges{{usergroup: "@target", add: []*model.User{{Id: "a", Username: "a"}}}}
	run := func() error {
		return p.updateUsergroupReport(context.Background(), p.getUsergroupSyncConfiguration(), changes)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	delete(api.posts, "post-2")
	delete(api.kv, usergroupAlertKeyPrefix+config.GoogleGroupsUsergroupSyncReportChannelID)
	api.posts["post-1"].Message = "@channel " + api.posts["post-1"].Message
	if err := run(); err != nil || api.creates != 2 || strings.Contains(api.posts["post-1"].Message, "@channel") {
		t.Fatalf("unchanged legacy report triggered alert: err=%v posts=%v", err, api.posts)
	}
	changes[0].add = append(changes[0].add, &model.User{Id: "b", Username: "b"})
	if err := run(); err != nil || api.posts["post-3"] == nil {
		t.Fatalf("changed legacy report did not alert: err=%v posts=%v", err, api.posts)
	}
	api.posts["post-3"].UserId = "other"
	changes = nil
	if err := run(); err == nil || api.posts["post-3"] == nil {
		t.Fatalf("deleted an unowned alert: err=%v posts=%v", err, api.posts)
	}
	delete(api.posts, "post-3")
	if err := run(); err != nil {
		t.Fatalf("manually deleted alert prevented cleanup: %v", err)
	}
}

func TestGoogleUsergroupSync(t *testing.T) {
	googleFailure := false
	key := setupGoogleTestTransport(t, func(request *http.Request) (int, string) {
		if request.URL.Host == "oauth2.googleapis.com" {
			if err := request.ParseForm(); err != nil {
				t.Fatal(err)
			}
			parts := strings.Split(request.Form.Get("assertion"), ".")
			if len(parts) != 3 {
				t.Fatal("invalid JWT")
			}
			data, err := base64.RawURLEncoding.DecodeString(parts[1])
			if err != nil {
				t.Fatal(err)
			}
			var claims struct {
				Subject string `json:"sub"`
			}
			if err := json.Unmarshal(data, &claims); err != nil || claims.Subject != "admin@fysiksektionen.se" {
				t.Fatalf("delegation claims %s: %v", data, err)
			}
			return http.StatusOK, `{"access_token":"token"}`
		}
		switch request.URL.Path {
		case "/admin/directory/v1/groups/team@fysiksektionen.se":
			return http.StatusOK, `{"id":"google","email":"team@fysiksektionen.se"}`
		case "/admin/directory/v1/groups/google/members":
			if googleFailure {
				return http.StatusForbidden, `{}`
			}
			if request.URL.Query().Get("includeDerivedMembership") != "true" {
				t.Fatal("derived membership not requested")
			}
			return http.StatusOK, `{"members":[{"email":"kept@fysiksektionen.se","type":"USER"},{"email":"add@fysiksektionen.se","type":"USER"},{"email":"excluded@fysiksektionen.se","type":"USER"},{"email":"nested@fysiksektionen.se","type":"GROUP"}]}`
		default:
			t.Fatalf("unexpected request %s", request.URL)
			return http.StatusNotFound, `{}`
		}
	})
	config := &configuration{GroupManagementEnabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true, GoogleGroupsSyncDomain: "fysiksektionen.se", GoogleGroupsSyncAdminEmail: "admin@fysiksektionen.se", GoogleGroupsSyncServiceAccountKey: key}
	excluded := model.NewId()
	sync := googleUsergroupSync{Usergroup: "@target", GroupEmail: "team@fysiksektionen.se", ExcludedUsers: []string{excluded}}
	config.GoogleGroupsUsergroupSyncs = []googleUsergroupSync{sync}
	for _, reportOnly := range []bool{false, true} {
		for _, change := range []string{"reload", "unrelated", "disabled", "changed and restored"} {
			t.Run(fmt.Sprintf("configuration/%t/%s", reportOnly, change), func(t *testing.T) {
				initial := config.Clone()
				initial.GoogleGroupsUsergroupSyncReportOnly = reportOnly
				initial.GoogleGroupsUsergroupSyncReportChannelID = model.NewId()
				api := &usergroupSyncTestAPI{
					googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
						categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}},
						users: map[string]*model.User{
							"add@fysiksektionen.se": {Id: "add", Username: "add"},
						},
					},
					members: []*model.User{{Id: "old", Username: "old"}},
					posts:   map[string]*model.Post{},
				}
				p := &Plugin{configuration: initial, pluginBot: model.Bot{UserId: "bot"}}
				p.SetAPI(api)
				api.onListMembers = func() {
					api.onListMembers = nil
					next := initial.Clone()
					switch change {
					case "unrelated":
						next.AuditLevel = auditAll
					case "disabled", "changed and restored":
						next.UsergroupSyncEnabled = false
					}
					p.setConfiguration(next)
					if change == "changed and restored" {
						p.setConfiguration(initial.Clone())
					}
				}
				err := p.runGoogleUsergroupSyncs(context.Background())
				wantSuccess := change == "reload" || change == "unrelated"
				if (err == nil) != wantSuccess {
					t.Fatalf("sync error = %v, want success %t", err, wantSuccess)
				}
				if !wantSuccess {
					if len(api.added) != 0 || len(api.removed) != 0 || len(api.posts) != 0 {
						t.Fatalf("stale sync produced effects: added=%v removed=%v posts=%v", api.added, api.removed, api.posts)
					}
				} else if reportOnly {
					report := api.posts["post-1"]
					if len(api.posts) != 2 || report == nil ||
						report.ChannelId != initial.GoogleGroupsUsergroupSyncReportChannelID ||
						!strings.Contains(report.Message, "@target") || !strings.Contains(report.Message, "@add") ||
						!strings.Contains(report.Message, "@old") || len(api.added) != 0 || len(api.removed) != 0 {
						t.Fatalf("report sync effects: added=%v removed=%v posts=%v", api.added, api.removed, api.posts)
					}
				} else if !reflect.DeepEqual(api.added, []string{"add"}) || !reflect.DeepEqual(api.removed, []string{"old"}) {
					t.Fatalf("sync effects: added=%v removed=%v", api.added, api.removed)
				}
			})
		}
	}
	for _, failure := range []string{"", "google", "lookup", "list", "add"} {
		t.Run(failure, func(t *testing.T) {
			googleFailure = failure == "google"
			api := &usergroupSyncTestAPI{
				googleGroupSyncTestAPI: &googleGroupSyncTestAPI{categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}}, systemAdmins: map[string]bool{"system": true}, users: map[string]*model.User{
					"kept@fysiksektionen.se":     {Id: "kept"},
					"add@fysiksektionen.se":      {Id: "add"},
					"excluded@fysiksektionen.se": {Id: excluded},
				}},
				lookupFail: failure == "lookup", listFail: failure == "list", addFail: failure == "add",
			}
			for i := 0; i < 200; i++ {
				api.members = append(api.members, &model.User{Id: fmt.Sprintf("old-%d", i)})
			}
			api.members = append(api.members, &model.User{Id: "kept"}, &model.User{Id: excluded})
			p := &Plugin{configuration: config}
			p.SetAPI(api)
			err := p.syncGoogleUsergroup(context.Background(), p.getUsergroupSyncConfiguration(), sync, config.GoogleGroupsSyncAdminEmail)
			if failure != "" {
				if err == nil || len(api.removed) != 0 {
					t.Fatalf("failure %s: error=%v, removals=%v", failure, err, api.removed)
				}
				if err := p.runLockedGoogleUsergroupSyncs(context.Background(), "2026-11-28", false); err == nil || len(api.kv[usergroupDailySyncDateKey]) != 0 {
					t.Fatalf("failed daily sync was marked complete: error=%v date=%q", err, api.kv[usergroupDailySyncDateKey])
				}
				return
			}
			if err != nil || !reflect.DeepEqual(api.added, []string{"add"}) || len(api.removed) != 201 {
				t.Fatalf("error=%v added=%v removed=%v", err, api.added, api.removed)
			}
			foundExcluded := false
			for _, id := range api.removed {
				if id == "kept" {
					t.Fatal("removed a matching member")
				}
				foundExcluded = foundExcluded || id == excluded
			}
			if !foundExcluded {
				t.Fatal("excluded member was not removed")
			}
			api.posts = map[string]*model.Post{}
			p.pluginBot.UserId = "bot"
			for _, level := range []string{auditUsers, auditAll} {
				auditConfig := config.Clone()
				auditConfig.AuditChannelID = "audit"
				auditConfig.AuditLevel = level
				p.setConfiguration(auditConfig)
				if err := p.syncGoogleUsergroup(context.Background(), p.getUsergroupSyncConfiguration(), sync, auditConfig.GoogleGroupsSyncAdminEmail); err != nil {
					t.Fatal(err)
				}
				if want := 0; level == auditAll {
					if api.creates != 1 {
						t.Fatalf("scheduled changes at %s: got %d audit posts", level, api.creates)
					}
				} else if api.creates != want {
					t.Fatalf("scheduled changes at %s: got %d audit posts", level, api.creates)
				}
			}
			p.setConfiguration(config)
			api.added = nil
			api.removed = nil
			p.runGoogleUsergroupSyncs(context.Background())
			if !reflect.DeepEqual(api.added, []string{"add"}) || len(api.removed) != 201 {
				t.Fatalf("scheduled sync: added=%v removed=%d", api.added, len(api.removed))
			}
			api.added = nil
			api.removed = nil
			r := httptest.NewRequest(http.MethodPost, "/google-groups/usergroup-syncs/run", nil)
			r.Header.Set("Mattermost-User-Id", "system")
			w := httptest.NewRecorder()
			p.ServeHTTP(nil, w, r)
			if w.Code != http.StatusOK || !reflect.DeepEqual(api.added, []string{"add"}) || len(api.removed) != 201 {
				t.Fatalf("manual sync: status=%d body=%s added=%v removed=%d", w.Code, w.Body, api.added, len(api.removed))
			}
			api.added = nil
			api.removed = nil
			hourlyConfig := config.Clone()
			hourlyConfig.GoogleGroupsSyncMode = "hourly"
			p.setConfiguration(hourlyConfig)
			p.runGoogleGroupSyncJobs(context.Background())
			if len(api.added) != 0 || len(api.removed) != 0 {
				t.Fatalf("hourly worker ran usergroup sync: added=%v removed=%d", api.added, len(api.removed))
			}
			continuousConfig := config.Clone()
			continuousConfig.GoogleGroupsSyncMode = "continuous"
			continuousConfig.GoogleGroupsSyncDelaySeconds = 10
			p.setConfiguration(continuousConfig)
			p.runGoogleGroupSyncJobs(context.Background())
			if len(api.added) != 0 || len(api.removed) != 0 {
				t.Fatalf("hourly worker ran usergroup sync: added=%v removed=%d", api.added, len(api.removed))
			}
			other := &Plugin{configuration: continuousConfig}
			other.SetAPI(api)
			if err := other.runLockedGoogleUsergroupSyncs(context.Background(), "2026-11-28", false); err != nil ||
				!reflect.DeepEqual(api.added, []string{"add"}) || len(api.removed) != 201 {
				t.Fatalf("daily sync: error=%v added=%v removed=%d", err, api.added, len(api.removed))
			}
			api.added = nil
			api.removed = nil
			if err := p.runLockedGoogleUsergroupSyncs(context.Background(), "2026-11-28", false); err != nil ||
				len(api.added) != 0 || len(api.removed) != 0 {
				t.Fatalf("duplicate daily sync: error=%v added=%v removed=%d", err, api.added, len(api.removed))
			}
			if err := p.runLockedGoogleUsergroupSyncs(context.Background(), "2026-11-28", true); err != nil ||
				!reflect.DeepEqual(api.added, []string{"add"}) {
				t.Fatalf("setup sync after daily sync: error=%v added=%v", err, api.added)
			}
		})
	}
}
