package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type testAPI struct {
	plugin.API
	config       configuration
	channels     map[string]*model.Channel
	posts        map[string]*model.Post
	channelErr   *model.AppError
	postErr      *model.AppError
	removeErr    *model.AppError
	statusErr    map[string]*model.AppError
	statusValues map[string]string
	removed      []*model.Reaction
	statuses     []string
	reports      []*model.Post
	logs         []string
	admin        bool
}

func (a *testAPI) HasPermissionTo(string, *model.Permission) bool { return a.admin }

func (a *testAPI) LoadPluginConfiguration(dest any) error {
	*dest.(*configuration) = a.config
	return nil
}

func (a *testAPI) GetChannel(id string) (*model.Channel, *model.AppError) {
	return a.channels[id], a.channelErr
}

func (a *testAPI) GetPost(id string) (*model.Post, *model.AppError) {
	return a.posts[id], a.postErr
}

func (a *testAPI) RemoveReaction(reaction *model.Reaction) *model.AppError {
	if a.removeErr == nil {
		a.removed = append(a.removed, reaction)
	}
	return a.removeErr
}

func (a *testAPI) UpdateUserStatus(userID, status string) (*model.Status, *model.AppError) {
	a.statuses = append(a.statuses, userID+":"+status)
	if value, ok := a.statusValues[userID]; ok {
		status = value
	}
	return &model.Status{UserId: userID, Status: status}, a.statusErr[userID]
}

func (a *testAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.reports = append(a.reports, post)
	return post, nil
}

func (a *testAPI) LogError(message string, _ ...any) {
	a.logs = append(a.logs, message)
}

func newTestPlugin() (*Plugin, *testAPI) {
	api := &testAPI{
		channels: map[string]*model.Channel{
			"inside":  {Id: "inside", TeamId: "team"},
			"outside": {Id: "outside", TeamId: "other"},
			"dm":      {Id: "dm", Type: model.ChannelTypeDirect},
			"group":   {Id: "group", Type: model.ChannelTypeGroup},
		},
		posts: map[string]*model.Post{
			"inside":  {Id: "inside", ChannelId: "inside"},
			"outside": {Id: "outside", ChannelId: "outside"},
			"dm":      {Id: "dm", ChannelId: "dm"},
			"group":   {Id: "group", ChannelId: "group"},
		},
	}
	p := &Plugin{config: configuration{EmojiEnabled: true, EmojiRules: []emojiRule{{Emojis: []string{"fohserietserdig"}, Replacement: ":eyes:"}, {Emojis: []string{"wave"}, Replacement: ":heart:"}}, Fohsare: []string{"fohsare"}, Teams: []string{"team"}, AuditLevel: "all", AuditChannelID: "audit", ErrorChannelID: "errors"}, botID: "bot"}
	p.SetAPI(api)
	return p, api
}

func TestMessageProtection(t *testing.T) {
	for _, update := range []bool{false, true} {
		t.Run(map[bool]string{false: "post", true: "edit"}[update], func(t *testing.T) {
			p, api := newTestPlugin()
			call := func(post *model.Post) (*model.Post, string) {
				if update {
					old := post.Clone()
					old.Message = "previous message"
					return p.MessageWillBeUpdated(nil, post, old)
				}
				return p.MessageWillBePosted(nil, post)
			}
			original := &model.Post{Id: "post", UserId: "user", ChannelId: "inside", Message: "hello :fohserietserdig: :wave: :heart:"}
			got, reason := call(original)
			if reason != "" || got == nil || got.Message != "hello :eyes: :heart: :heart:" || original.Message != "hello :fohserietserdig: :wave: :heart:" {
				t.Fatalf("replacement = %#v, reason = %q", got, reason)
			}
			if len(api.reports) != 1 || api.reports[0].ChannelId != "audit" || !strings.Contains(api.reports[0].Message, "before the post was committed") || strings.Contains(api.reports[0].Message, "hello") {
				t.Fatalf("audit = %#v", api.reports)
			}
			for _, post := range []*model.Post{
				{UserId: "fohsare", ChannelId: "inside", Message: ":fohserietserdig:"},
				{UserId: "user", ChannelId: "outside", Message: ":fohserietserdig:"},
				{UserId: "user", ChannelId: "dm", Message: ":fohserietserdig:"},
				{UserId: "user", ChannelId: "group", Message: ":fohserietserdig:"},
				{UserId: "user", ChannelId: "inside", Message: ":eyes:"},
			} {
				got, reason = call(post)
				if got != post || reason != "" {
					t.Fatalf("unexpected modification: %#v %q", got, reason)
				}
			}
			p.config.IncludeDirectMessages = true
			for _, channelID := range []string{"dm", "group"} {
				got, reason = call(&model.Post{UserId: "user", ChannelId: channelID, Message: ":fohserietserdig:"})
				if reason != "" || got.Message != ":eyes:" {
					t.Fatalf("included %s was not protected: %#v %q", channelID, got, reason)
				}
			}
			outside := &model.Post{UserId: "user", ChannelId: "outside", Message: ":fohserietserdig:"}
			if got, _ = call(outside); got != outside {
				t.Fatal("including direct messages must not affect other teams")
			}
			p.config.Teams = nil
			if got, _ = call(outside); got != outside {
				t.Fatal("empty team selection must not cover any teams")
			}
			p.config.Teams = []string{"team"}
			p.config.AllTeams = true
			got, reason = call(outside)
			if reason != "" || got.Message != ":eyes:" {
				t.Fatal("all-teams option must cover unselected teams")
			}
			p.config.Teams = nil
			got, reason = call(outside)
			if reason != "" || got.Message != ":eyes:" {
				t.Fatal("all-teams option must work with an empty team selection")
			}
			p.config.IncludeDirectMessages = false
			for _, channelID := range []string{"dm", "group"} {
				post := &model.Post{UserId: "user", ChannelId: channelID, Message: ":fohserietserdig:"}
				if got, _ = call(post); got != post {
					t.Fatalf("all-teams option must not include %s", channelID)
				}
			}
			p.config.EmojiEnabled = false
			post := &model.Post{UserId: "user", ChannelId: "inside", Message: ":fohserietserdig:"}
			if got, _ = call(post); got != post {
				t.Fatal("disabled protection modified a message")
			}
		})
	}
}

func TestMessageUpdateWithUnchangedTextDoesNotLookUpChannel(t *testing.T) {
	p, api := newTestPlugin()
	post := &model.Post{Id: "post", UserId: "user", ChannelId: "missing", Message: "unchanged"}
	got, reason := p.MessageWillBeUpdated(nil, post, post.Clone())
	if got != post || reason != "" || len(api.logs) != 0 || len(api.reports) != 0 {
		t.Fatalf("unchanged edit triggered processing: got=%+v reason=%q logs=%v reports=%v", got, reason, api.logs, api.reports)
	}
}

func TestReactionTeamScope(t *testing.T) {
	p, api := newTestPlugin()
	reaction := &model.Reaction{PostId: "outside", UserId: "user", EmojiName: "fohserietserdig"}
	p.config.Teams = nil
	p.ReactionHasBeenAdded(nil, reaction)
	if len(api.removed) != 0 {
		t.Fatal("empty team selection removed a reaction")
	}
	p.config.Teams = []string{"team"}
	p.config.AllTeams = true
	p.ReactionHasBeenAdded(nil, reaction)
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "dm", UserId: "user", EmojiName: "fohserietserdig"})
	if len(api.removed) != 1 || api.removed[0] != reaction {
		t.Fatalf("all-teams reaction scope: %v", api.removed)
	}
}

func TestAuditDisabled(t *testing.T) {
	p, api := newTestPlugin()
	p.config.AuditLevel = "none"
	p.MessageWillBePosted(nil, &model.Post{UserId: "user", ChannelId: "inside", Message: ":fohserietserdig:"})
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "inside", UserId: "user", EmojiName: "fohserietserdig"})
	if len(api.reports) != 0 || len(api.removed) != 1 {
		t.Fatalf("audit disabled: reports %v, removals %v", api.reports, api.removed)
	}
}

func TestReactionProtectionAndFailures(t *testing.T) {
	p, api := newTestPlugin()
	for _, reaction := range []*model.Reaction{
		{PostId: "inside", UserId: "fohsare", EmojiName: "fohserietserdig"},
		{PostId: "outside", UserId: "user", EmojiName: "fohserietserdig"},
		{PostId: "dm", UserId: "user", EmojiName: "fohserietserdig"},
		{PostId: "group", UserId: "user", EmojiName: "fohserietserdig"},
		{PostId: "inside", UserId: "user", EmojiName: "eyes"},
	} {
		p.ReactionHasBeenAdded(nil, reaction)
	}
	reaction := &model.Reaction{PostId: "inside", UserId: "user", EmojiName: "wave", ChannelId: "outside"}
	p.ReactionHasBeenAdded(nil, reaction)
	if len(api.removed) != 1 || api.removed[0] != reaction || len(api.reports) != 1 || !strings.Contains(api.reports[0].Message, "removed") {
		t.Fatalf("removed = %v, reports = %v", api.removed, api.reports)
	}
	p.config.IncludeDirectMessages = true
	for _, postID := range []string{"dm", "group"} {
		p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: postID, UserId: "user", EmojiName: "fohserietserdig"})
	}
	if len(api.removed) != 3 || len(api.reports) != 3 {
		t.Fatalf("included direct/group reactions not removed: %v", api.removed)
	}
	api.removeErr = model.NewAppError("remove", "error", nil, "sensitive", http.StatusForbidden)
	p.ReactionHasBeenAdded(nil, reaction)
	if len(api.removed) != 3 || len(api.reports) != 4 || api.reports[3].ChannelId != "errors" || strings.Contains(api.reports[3].Message, "sensitive") {
		t.Fatalf("failed removal reports = %v", api.reports)
	}
	p.config.EmojiEnabled = false
	p.ReactionHasBeenAdded(nil, reaction)
	if len(api.reports) != 4 {
		t.Fatal("disabled protection processed reaction")
	}
}

func TestChannelLookupFailures(t *testing.T) {
	p, api := newTestPlugin()
	api.channelErr = model.NewAppError("channel", "error", nil, "sensitive", http.StatusServiceUnavailable)
	post := &model.Post{UserId: "user", ChannelId: "inside", Message: ":fohserietserdig:"}
	if got, reason := p.MessageWillBePosted(nil, post); got != nil || reason == "" {
		t.Fatalf("failed lookup must reject: %v %q", got, reason)
	}
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "inside", UserId: "user", EmojiName: "fohserietserdig"})
	if len(api.removed) != 0 || len(api.logs) != 2 || len(api.reports) != 1 || strings.Contains(api.reports[0].Message, "sensitive") {
		t.Fatalf("failed lookup: removals %v, logs %v, reports %v", api.removed, api.logs, api.reports)
	}
}

func TestEmojiConfiguration(t *testing.T) {
	p, api := newTestPlugin()
	api.config = configuration{EmojiEnabled: true, EmojiRules: []emojiRule{{Emojis: []string{":wave:", ":heart:"}, Replacement: ":eyes:"}}}
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.config.EmojiRules[0].Emojis, []string{"wave", "heart"}) {
		t.Fatalf("configured emoji = %v", p.config.EmojiRules)
	}
	for _, invalid := range []string{"wave", "::", ":two words:", ":two:parts:", ":eyes:"} {
		api.config.EmojiRules = []emojiRule{{Emojis: []string{invalid}, Replacement: ":eyes:"}}
		if err := p.OnConfigurationChange(); err == nil {
			t.Fatalf("accepted invalid emoji %q", invalid)
		}
		if !reflect.DeepEqual(p.config.EmojiRules[0].Emojis, []string{"wave", "heart"}) {
			t.Fatal("invalid configuration replaced active settings")
		}
	}
	for _, rules := range [][]emojiRule{
		{{Emojis: []string{":wave:"}, Replacement: "eyes"}},
		{{Emojis: []string{":wave:"}, Replacement: ":eyes:"}, {Emojis: []string{":wave:"}, Replacement: ":heart:"}},
		{{Emojis: []string{":wave:"}, Replacement: ":heart:"}, {Emojis: []string{":heart:"}, Replacement: ":eyes:"}},
		{{Replacement: ":eyes:"}},
	} {
		api.config.EmojiRules = rules
		if err := p.OnConfigurationChange(); err == nil {
			t.Fatalf("accepted invalid rules %v", rules)
		}
	}
	api.config.EmojiRules = nil
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	post := &model.Post{UserId: "user", ChannelId: "inside", Message: ":wave:"}
	if got, _ := p.MessageWillBePosted(nil, post); got != post {
		t.Fatal("empty emoji selection must not modify messages")
	}
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "inside", UserId: "user", EmojiName: "wave"})
	if len(api.removed) != 0 {
		t.Fatal("empty emoji selection must not remove reactions")
	}
}

func TestStatusRefresh(t *testing.T) {
	p, api := newTestPlugin()
	p.config.StatusEnabled = true
	p.config.Fohsare = []string{"one", "two"}
	api.statusErr = map[string]*model.AppError{"one": model.NewAppError("status", "error", nil, "sensitive", 503)}
	p.refreshStatuses(context.Background())
	if !reflect.DeepEqual(api.statuses, []string{"one:online", "two:online"}) || len(api.reports) != 1 || api.reports[0].ChannelId != "errors" || strings.Contains(api.reports[0].Message, "sensitive") {
		t.Fatalf("statuses = %v, reports = %v", api.statuses, api.reports)
	}
	p.config.StatusEnabled = false
	p.refreshStatuses(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.config.StatusEnabled = true
	p.refreshStatuses(ctx)
	if len(api.statuses) != 2 {
		t.Fatalf("disabled or cancelled refresh ran: %v", api.statuses)
	}
	p.config.Fohsare = []string{"two"}
	p.refreshStatuses(context.Background())
	if !reflect.DeepEqual(api.statuses, []string{"one:online", "two:online", "two:online"}) {
		t.Fatalf("changed users = %v", api.statuses)
	}
	api.statusValues = map[string]string{"two": model.StatusOffline}
	p.refreshStatuses(context.Background())
	if len(api.reports) != 2 || api.reports[1].ChannelId != "errors" {
		t.Fatalf("non-online result was not reported: %v", api.reports)
	}
}

type statusWorkerAPI struct {
	plugin.API
	calls chan string
}

func (a *statusWorkerAPI) UpdateUserStatus(userID, status string) (*model.Status, *model.AppError) {
	a.calls <- userID + ":" + status
	return &model.Status{UserId: userID, Status: status}, nil
}

func TestStatusWorkerRefreshesAndStops(t *testing.T) {
	api := &statusWorkerAPI{calls: make(chan string, 10)}
	p := &Plugin{config: configuration{StatusEnabled: true, Fohsare: []string{"user"}}}
	p.SetAPI(api)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.runStatusWorker(ctx, nil, 20*time.Millisecond)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for i := 0; i < 2; i++ {
		select {
		case got := <-api.calls:
			if got != "user:online" {
				t.Fatalf("unexpected status update: %s", got)
			}
		case <-time.After(time.Second):
			t.Fatal("status refresh did not run")
		}
	}
}

func TestDashboardStatusIsAdminOnlyAndReportsInvalidConfiguration(t *testing.T) {
	p, api := newTestPlugin()
	api.config = configuration{EmojiEnabled: true, EmojiRules: []emojiRule{{Replacement: ":eyes:"}}}
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("invalid rules were accepted")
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
	if len(body.Items) == 0 || body.Items[0].Label != "Configuration" || body.Items[0].Level != "error" {
		t.Fatalf("status = %+v", body.Items)
	}
}
