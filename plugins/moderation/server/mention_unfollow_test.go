package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
)

type unfollowTestAPI struct {
	*reviewTestAPI
	root        *model.Post
	thread      *model.PostList
	members     model.ChannelMembers
	users       map[string]*model.User
	groups      map[string][]*model.User
	siteURL     string
	revoked     string
	denyPosting bool
	kvSets      int
}

func (a *unfollowTestAPI) HasPermissionToChannel(_ string, _ string, permission *model.Permission) bool {
	if permission.Id == model.PermissionCreatePost.Id && a.denyPosting {
		return false
	}
	return permission.Id == model.PermissionCreatePost.Id || permission.Id == model.PermissionReadChannelContent.Id
}
func (a *unfollowTestAPI) HasPermissionTo(_ string, permission *model.Permission) bool {
	return permission.Id == model.PermissionEditOtherUsers.Id
}
func (a *unfollowTestAPI) GetPost(id string) (*model.Post, *model.AppError) {
	if a.root != nil && a.root.Id == id {
		return a.root, nil
	}
	return nil, model.NewAppError("test", "not_found", nil, "", http.StatusNotFound)
}
func (a *unfollowTestAPI) GetPostsForChannel(string, int, int) (*model.PostList, *model.AppError) {
	return &model.PostList{Order: []string{a.root.Id}, Posts: map[string]*model.Post{a.root.Id: a.root}}, nil
}
func (a *unfollowTestAPI) GetPostThread(string) (*model.PostList, *model.AppError) {
	return a.thread, nil
}
func (a *unfollowTestAPI) GetChannelMembers(_ string, page, perPage int) (model.ChannelMembers, *model.AppError) {
	start := min(page*perPage, len(a.members))
	return a.members[start:min(start+perPage, len(a.members))], nil
}
func (a *unfollowTestAPI) GetChannelMember(_ string, userID string) (*model.ChannelMember, *model.AppError) {
	for _, member := range a.members {
		if member.UserId == userID {
			return &member, nil
		}
	}
	return nil, model.NewAppError("test", "not_found", nil, "", http.StatusNotFound)
}
func (a *unfollowTestAPI) GetUser(id string) (*model.User, *model.AppError) {
	return a.users[id], nil
}
func (a *unfollowTestAPI) GetConfig() *model.Config {
	return &model.Config{ServiceSettings: model.ServiceSettings{SiteURL: &a.siteURL}}
}
func (a *unfollowTestAPI) CreateSession(session *model.Session) (*model.Session, *model.AppError) {
	session.Id = model.NewId()
	session.Token = "test-session-token"
	return session, nil
}
func (a *unfollowTestAPI) RevokeSession(id string) *model.AppError {
	a.revoked = id
	return nil
}
func (a *unfollowTestAPI) GetGroupByName(name string) (*model.Group, *model.AppError) {
	if _, ok := a.groups[name]; ok {
		return &model.Group{Id: name}, nil
	}
	return nil, model.NewAppError("test", "not_found", nil, "", http.StatusNotFound)
}
func (a *unfollowTestAPI) GetGroupMemberUsers(id string, page, _ int) ([]*model.User, *model.AppError) {
	if page != 0 {
		return nil, nil
	}
	return a.groups[id], nil
}
func (a *unfollowTestAPI) KVList(page, perPage int) ([]string, *model.AppError) {
	var keys []string
	for key := range a.values {
		keys = append(keys, key)
	}
	start := page * perPage
	if start >= len(keys) {
		return nil, nil
	}
	return keys[start:min(start+perPage, len(keys))], nil
}

func (a *unfollowTestAPI) KVSet(key string, value []byte) *model.AppError {
	a.kvSets++
	a.values[key] = bytes.Clone(value)
	return nil
}

func (a *unfollowTestAPI) KVCompareAndSet(key string, old, updated []byte) (bool, *model.AppError) {
	if !bytes.Equal(a.values[key], old) {
		return false, nil
	}
	a.values[key] = bytes.Clone(updated)
	return true, nil
}

func newUnfollowTest() (*Plugin, *unfollowTestAPI, *unfollowJob) {
	base := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
	api := &unfollowTestAPI{reviewTestAPI: base, users: map[string]*model.User{}, groups: map[string][]*model.User{}}
	p := newMentionPlugin(base.mentionTestAPI, &configuration{MentionLimits_OnOffBool: true})
	p.SetAPI(api)
	p.unfollowBot = model.Bot{UserId: model.NewId()}
	p.unfollowWorker = worker.Start(context.Background())
	job := &unfollowJob{
		ID: model.NewId(), AuthorID: model.NewId(), ChannelID: mentionChannelID,
		TeamID: mentionTeamID, PostID: model.NewId(), CreatedAt: time.Now().UnixMilli(),
	}
	api.root = &model.Post{Id: job.PostID, UserId: job.AuthorID, ChannelId: job.ChannelID, Message: "@channel @alice"}
	api.root.AddProp(unfollowPostProp, job.ID)
	reply := &model.Post{Id: model.NewId(), RootId: job.PostID, UserId: model.NewId(), ChannelId: job.ChannelID, Message: "reply"}
	api.thread = &model.PostList{Posts: map[string]*model.Post{api.root.Id: api.root, reply.Id: reply}}
	return p, api, job
}

func TestUnfollowProtectsIdentifiableFollowers(t *testing.T) {
	p, api, job := newUnfollowTest()
	var targets []string
	explicitFollower := model.NewId()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(r.URL.Path, explicitFollower) {
				_, _ = w.Write([]byte(`{"last_viewed_at":100}`))
			} else {
				_, _ = w.Write([]byte(`{"last_viewed_at":0}`))
			}

			return
		}
		if r.Method != http.MethodDelete {
			t.Errorf("unexpected method %s", r.Method)
		}
		targets = append(targets, r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	rest := &unfollowREST{
		plugin: p, client: model.NewAPIv4Client(server.URL),
		session: &model.Session{ExpiresAt: time.Now().Add(time.Hour).UnixMilli()},
	}
	add := func(id, username string, props model.StringMap, notify model.StringMap) {
		api.members = append(api.members, model.ChannelMember{UserId: id, ChannelId: job.ChannelID, NotifyProps: props})
		api.users[id] = &model.User{Id: id, Username: username, NotifyProps: notify}
	}
	add(job.AuthorID, "author", nil, nil)
	add(model.NewId(), "alice", nil, nil)
	add(model.NewId(), "auto", model.StringMap{model.ChannelAutoFollowThreads: model.ChannelAutoFollowThreadsOn}, nil)
	add(model.NewId(), "globaloff", nil, model.StringMap{model.ChannelMentionAutoFollowThreadsProp: "false"})
	add(explicitFollower, "explicit", nil, nil)
	groupUser := model.NewId()
	add(groupUser, "groupmember", nil, nil)
	api.groups["group"] = []*model.User{{Id: groupUser}}
	api.root.Message += " @group"
	for _, post := range api.thread.Posts {
		if post.RootId != "" {
			add(post.UserId, "replyauthor", nil, nil)
		}
	}
	target := model.NewId()
	add(target, "ordinary", nil, nil)
	done, err := p.runUnfollowJob(context.Background(), rest, job)
	if err != nil || !done || len(targets) != 1 || !strings.Contains(targets[0], target) {
		t.Fatalf("unexpected unfollow outcome: done=%t err=%v targets=%v", done, err, targets)
	}
	if !job.Handled[target] {
		t.Fatal("successful progress was not recorded")
	}
}

func TestUnfollowProgressIsSavedOncePerPage(t *testing.T) {
	p, api, job := newUnfollowTest()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, "/users/me") {
				_ = json.NewEncoder(w).Encode(map[string]string{"id": p.unfollowBot.UserId})
				return
			}
			_, _ = w.Write([]byte(`{"last_viewed_at":0}`))
			return
		}
		if r.Method != http.MethodDelete {
			t.Errorf("unexpected method %s", r.Method)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	api.siteURL = server.URL
	api.users[p.unfollowBot.UserId] = &model.User{Id: p.unfollowBot.UserId, IsBot: true, Roles: "system_user system_admin"}
	for i := 0; i < unfollowPageSize+1; i++ {
		id := model.NewId()
		api.members = append(api.members, model.ChannelMember{UserId: id, ChannelId: job.ChannelID})
		api.users[id] = &model.User{Id: id, Username: "member-" + id}
	}
	if err := p.saveUnfollowJob(job); err != nil {
		t.Fatal(err)
	}
	startingWrites := api.kvSets

	p.runUnfollowJobs(context.Background())
	writes := api.kvSets - startingWrites
	if writes != 1 {
		t.Fatalf("completed page caused %d KV writes, want one progress checkpoint", writes)
	}
	var persisted unfollowJob
	if err := json.Unmarshal(api.values[unfollowJobPrefix+job.ID], &persisted); err != nil {
		t.Fatal(err)
	}
	if len(persisted.Handled) != unfollowPageSize || persisted.Page != 1 {
		t.Fatalf("saved progress = %+v; want %d handled, page 1", persisted, unfollowPageSize)
	}
}

func TestUserMentionKeysRequireExactMentionTokens(t *testing.T) {
	user := &model.User{
		Username:    "different",
		NotifyProps: map[string]string{model.MentionKeysNotifyProp: "alias, a phrase, @explicit"},
	}
	for _, test := range []struct {
		message string
		want    bool
	}{
		{"@explicit", true},
		{"@alias", true},
		{"explicit", false},
		{"@aliasx", false},
		{"@aliasö", false},
		{"the alias", true},
		{"hello, a phrase!", true},
		{"malias", false},
		{"email@alias", false},
	} {
		post := &model.Post{Id: model.NewId(), Message: test.message}
		thread := &model.PostList{Posts: map[string]*model.Post{post.Id: post}}
		if got := userMentioned(user, mentionedNames(thread), thread); got != test.want {
			t.Errorf("userMentioned(%q) = %t; want %t", test.message, got, test.want)
		}
	}
}

func TestUnfollowRetriesWithoutRepeatingCompletedMembers(t *testing.T) {
	p, api, job := newUnfollowTest()
	first, second := model.NewId(), model.NewId()
	for _, id := range []string{first, second} {
		api.users[id] = &model.User{Id: id, Username: id}
		api.members = append(api.members, model.ChannelMember{UserId: id})
	}
	calls := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"last_viewed_at":0}`))
			return
		}
		id := first
		if strings.Contains(r.URL.Path, second) {
			id = second
		}
		calls[id]++
		if id == second && calls[id] == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	rest := &unfollowREST{plugin: p, client: model.NewAPIv4Client(server.URL), session: &model.Session{ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}}
	if done, err := p.runUnfollowJob(context.Background(), rest, job); err == nil || done {
		t.Fatal("transient failure must leave the job retryable")
	}
	if done, err := p.runUnfollowJob(context.Background(), rest, job); err != nil || !done {
		t.Fatalf("retry failed: done=%t err=%v", done, err)
	}
	if calls[first] != 1 || calls[second] != 2 {
		t.Fatalf("completed work repeated: %v", calls)
	}
}

func TestUnfollowBeforeFirstReply(t *testing.T) {
	p, api, job := newUnfollowTest()
	api.thread.Posts = map[string]*model.Post{api.root.Id: api.root}
	target := model.NewId()
	api.members = model.ChannelMembers{{UserId: target, ChannelId: job.ChannelID}}
	api.users[target] = &model.User{Id: target, Username: "ordinary"}
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method)
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodDelete || !strings.Contains(r.URL.Path, target) {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	rest := &unfollowREST{plugin: p, client: model.NewAPIv4Client(server.URL), session: &model.Session{ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}}
	done, err := p.runUnfollowJob(context.Background(), rest, job)
	if err != nil || !done || len(requests) != 2 || requests[0] != http.MethodGet ||
		requests[1] != http.MethodDelete || !job.Handled[target] {
		t.Fatalf("unfollow before first reply: done=%t err=%v requests=%v", done, err, requests)
	}
}

func TestUnfollowRespectsDisablement(t *testing.T) {
	p, api, job := newUnfollowTest()
	if err := p.saveUnfollowJob(job); err != nil {
		t.Fatal(err)
	}
	p.configuration = &configuration{}
	p.runUnfollowJobs(context.Background())
	if len(api.values) != 0 {
		t.Fatal("disabled jobs must be removed without executing")
	}
}

func TestQueueUnfollowContainsNoMessage(t *testing.T) {
	p, api, _ := newUnfollowTest()
	post := mentionPost(model.NewId(), "@channel private content")
	decision := p.evaluateThresholdMentions(post, p.getConfiguration())
	if err := p.queueUnfollow(post, decision); err != nil {
		t.Fatal(err)
	}

	for _, value := range api.values {
		if strings.Contains(string(value), post.Message) {
			t.Fatal("unfollow job must not cache message content")
		}
		var job unfollowJob
		if err := json.Unmarshal(value, &job); err != nil {
			t.Fatal(err)
		}
		if job.NextAttempt-job.CreatedAt != unfollowInitialDelay.Milliseconds() {
			t.Fatal("queued work must wait for the initial delay")
		}
	}

	if post.GetProp(unfollowPostProp) == nil {
		t.Fatal("queued post lacks recovery marker")
	}
}

func TestIntermediateRootIsRecoverablyQueued(t *testing.T) {
	p, api, _ := newUnfollowTest()
	post := mentionPost(model.NewId(), "@channel")
	post.AddProp(unfollowPostProp, "forged")
	result, reason := p.MessageWillBePosted(nil, post)
	if result == nil || reason != "" {
		t.Fatalf("available unfollow protection should accept root: %q", reason)
	}
	id, ok := post.GetProp(unfollowPostProp).(string)
	if !ok || !model.IsValidId(id) || id == "forged" {
		t.Fatal("expected a fresh recovery marker")
	}
	var job unfollowJob
	if err := json.Unmarshal(api.values[unfollowJobPrefix+id], &job); err != nil {
		t.Fatal(err)
	}
	post.Id = model.NewId()
	post.CreateAt = time.Now().UnixMilli()
	api.root = post
	found, err := p.findUnfollowRoot(&job)
	if err != nil || found == nil || found.Id != post.Id {
		t.Fatalf("could not recover saved root: %v", err)
	}
	p.recordUnfollowRoot(post)
	if err := json.Unmarshal(api.values[unfollowJobPrefix+id], &job); err != nil || job.PostID != post.Id {
		t.Fatal("posted root association was not saved")
	}
}

func TestChannelMentionRootNotifiesAuthorAboutReplyProtection(t *testing.T) {
	for _, tc := range []struct {
		name        string
		channelType model.ChannelType
	}{
		{"public", model.ChannelTypeOpen},
		{"private", model.ChannelTypePrivate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, api, _ := newUnfollowTest()
			api.channel.Type = tc.channelType
			if tc.channelType == model.ChannelTypeOpen {
				p.configuration.limits.Defaults = typeLimits{
					RequireLock: channelTypeLimits{Public: limitValues{User: intp(30)}},
					Deny:        channelTypeLimits{Public: limitValues{User: intp(100)}},
				}
			}
			post := mentionPost(model.NewId(), "@channel announcement")
			if result, reason := p.MessageWillBePosted(nil, post); result == nil || reason != "" {
				t.Fatalf("intermediate-range root was not accepted: %q", reason)
			}
			post.Id = model.NewId()
			p.MessageHasBeenPosted(nil, post)
			if len(api.ephemeral) != 1 {
				t.Fatalf("got %d ephemeral notices, want 1", len(api.ephemeral))
			}
			notice := api.ephemeral[0]
			if notice.UserId != p.pluginBot.UserId || notice.ChannelId != post.ChannelId ||
				notice.RootId != "" || api.ephemeralRecipients[0] != post.UserId {
				t.Fatalf("unexpected channel notice or recipient: %+v recipients=%v", notice, api.ephemeralRecipients)
			}
			for _, text := range []string{"Your `@channel` mention still works as usual", "replies to its thread won't notify everyone", "large " + tc.name + " channel"} {
				if !strings.Contains(notice.Message, text) {
					t.Errorf("notice missing %q: %q", text, notice.Message)
				}
			}
		})
	}
}

func TestReplyProtectionNoticeOnlyForChannelMentionRoots(t *testing.T) {
	for _, tc := range []struct {
		name    string
		message string
		rootID  string
		marker  bool
	}{
		{"other global mention", "@here announcement", "", true},
		{"mention in code", "`@channel` announcement", "", true},
		{"thread reply", "@channel reply", model.NewId(), true},
		{"no queued protection", "@channel announcement", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, api, _ := newUnfollowTest()
			post := mentionPost(model.NewId(), tc.message)
			post.RootId = tc.rootID
			post.Id = model.NewId()
			if tc.marker {
				post.AddProp(unfollowPostProp, model.NewId())
			}
			p.MessageHasBeenPosted(nil, post)
			if len(api.ephemeral) != 0 {
				t.Fatalf("unexpected notice: %+v", api.ephemeral)
			}
		})
	}
}

func TestUnfollowMarkerPreservedOnEdit(t *testing.T) {
	p, api, job := newUnfollowTest()
	old := api.root.Clone()
	updated := api.root.Clone()
	updated.AddProp(unfollowPostProp, "forged")
	if _, reason := p.MessageWillBeUpdated(nil, updated, old); reason != "" {
		t.Fatal(reason)
	}
	if updated.GetProp(unfollowPostProp) != job.ID {
		t.Fatal("editing must preserve the original recovery marker")
	}
}

func TestUnfollowSessionIsAuthenticatedAndRevoked(t *testing.T) {
	p, api, _ := newUnfollowTest()
	botID := p.unfollowBotID()
	api.users[botID] = &model.User{Id: botID, IsBot: true, Roles: model.SystemAdminRoleId}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/users/me" || r.Header.Get("Authorization") != model.HeaderBearer+" test-session-token" {
			t.Error("session was not used for the expected local REST request")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		_ = json.NewEncoder(w).Encode(api.users[botID])
	}))
	defer server.Close()
	api.siteURL = server.URL
	rest := &unfollowREST{plugin: p}
	if err := rest.ensureSession(context.Background()); err != nil {
		t.Fatal(err)
	}
	sessionID := rest.session.Id
	rest.close()
	if api.revoked != sessionID || rest.session != nil || rest.client != nil {
		t.Fatal("short-lived session was not revoked and cleared")
	}
	for _, value := range api.values {
		if strings.Contains(string(value), "test-session-token") {
			t.Fatal("session token was persisted")
		}
	}
}

func TestUnfollowContinuesAfterPostOrPolicyChanges(t *testing.T) {
	tests := []struct {
		name   string
		change func(*unfollowTestAPI)
	}{
		{"author cannot post", func(api *unfollowTestAPI) { api.denyPosting = true }},
		{"channel now exceeds deny threshold", func(api *unfollowTestAPI) { api.mentionTestAPI.members = 101 }},
		{"channel below protection threshold", func(api *unfollowTestAPI) { api.mentionTestAPI.members = 1 }},
		{"mention removed by edit", func(api *unfollowTestAPI) { api.root.Message = "edited" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, api, job := newUnfollowTest()
			tt.change(api)
			target := model.NewId()
			api.members = model.ChannelMembers{{UserId: target, ChannelId: job.ChannelID}}
			api.users[target] = &model.User{Id: target, Username: "ordinary"}
			var targets []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					http.NotFound(w, r)
					return
				}
				if r.Method != http.MethodDelete {
					t.Errorf("unexpected method %s", r.Method)
				}
				targets = append(targets, r.URL.Path)
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()
			rest := &unfollowREST{plugin: p, client: model.NewAPIv4Client(server.URL), session: &model.Session{ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}}
			done, err := p.runUnfollowJob(context.Background(), rest, job)
			if err != nil || !done || len(targets) != 1 || !strings.Contains(targets[0], target) || !job.Handled[target] {
				t.Fatalf("unfollow did not complete: done=%t err=%v targets=%v", done, err, targets)
			}
		})
	}
}

func TestUnfollowRejectsInsecureRemoteSiteURL(t *testing.T) {
	p, api, _ := newUnfollowTest()
	api.siteURL = "http://example.test"
	if _, err := p.unfollowSiteURL(); err == nil {
		t.Fatal("remote unencrypted REST would expose the bot session")
	}
	api.siteURL = "http://127.0.0.1:8065"
	if _, err := p.unfollowSiteURL(); err != nil {
		t.Fatalf("loopback HTTP should be usable: %v", err)
	}
}

type unfollowStatusTestAPI struct {
	*unfollowTestAPI
	admin bool
}

func (a *unfollowStatusTestAPI) HasPermissionTo(string, *model.Permission) bool { return a.admin }

func TestDashboardStatusIsAdminOnlyAndCountsUnfollowJobs(t *testing.T) {
	p, base, job := newUnfollowTest()
	api := &unfollowStatusTestAPI{unfollowTestAPI: base}
	p.SetAPI(api)
	job.Attempts = 1
	if err := p.saveUnfollowJob(job); err != nil {
		t.Fatal(err)
	}
	request := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/status", nil)
		req.Header.Set("Mattermost-User-Id", "user")
		p.ServeHTTP(nil, recorder, req)
		return recorder
	}
	if code := request().Code; code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d", code)
	}
	api.admin = true
	var body struct {
		Items []struct{ Label, Value, Level string } `json:"items"`
	}
	if err := json.NewDecoder(request().Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	for _, item := range body.Items {
		if item.Label == "Queued unfollow jobs" {
			if item.Value != "1" || item.Level != "warning" {
				t.Fatalf("unfollow status = %+v", item)
			}
			return
		}
	}
	t.Fatalf("status = %+v", body.Items)
}
