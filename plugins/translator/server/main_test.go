package main

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mistral"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/translator/assets"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type translatorTestAPI struct {
	plugin.API
	user        *model.User
	bot         *model.Bot
	config      configuration
	posts       []*model.Post
	profileID   string
	profileData []byte
	profileErr  *model.AppError
}

type translatorReactionTestAPI struct {
	*translatorTestAPI
	plugin  *Plugin
	removed bool
}

func (a *translatorReactionTestAPI) GetChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
}
func (a *translatorReactionTestAPI) GetReactions(string) ([]*model.Reaction, *model.AppError) {
	return nil, nil
}
func (a *translatorReactionTestAPI) AddReaction(r *model.Reaction) (*model.Reaction, *model.AppError) {
	return r, nil
}
func (a *translatorReactionTestAPI) RemoveReaction(*model.Reaction) *model.AppError {
	a.removed = true
	return nil
}
func (a *translatorReactionTestAPI) GetPost(id string) (*model.Post, *model.AppError) {
	a.plugin.configurationLock.Lock()
	a.plugin.configuration = &configuration{}
	a.plugin.configurationLock.Unlock()
	return &model.Post{Id: id, Message: "message"}, nil
}

func TestDisabledTranslationRemovesUnfinishedReactionMarker(t *testing.T) {
	p := &Plugin{translatorBot: model.Bot{UserId: "bot"}, configuration: &configuration{TranslatorBot_OnOffBool: true}}
	api := &translatorReactionTestAPI{translatorTestAPI: &translatorTestAPI{}, plugin: p}
	p.SetAPI(api)
	p.ReactionHasBeenAdded(nil, &model.Reaction{UserId: "user", ChannelId: "channel", PostId: "post", EmojiName: "english"})
	if !api.removed {
		t.Fatal("unfinished reaction marker was not removed")
	}
}

func (a *translatorTestAPI) GetPluginID() string     { return "translator" }
func (a *translatorTestAPI) LogError(string, ...any) {}
func (a *translatorTestAPI) KVSetWithOptions(string, []byte, model.PluginKVSetOptions) (bool, *model.AppError) {
	return true, nil
}
func (a *translatorTestAPI) GetUserByUsername(string) (*model.User, *model.AppError) {
	if a.user == nil {
		return nil, &model.AppError{StatusCode: http.StatusNotFound}
	}
	return a.user, nil
}
func (a *translatorTestAPI) GetBot(string, bool) (*model.Bot, *model.AppError) {
	return a.bot, nil
}
func (a *translatorTestAPI) CreateBot(bot *model.Bot) (*model.Bot, *model.AppError) {
	a.bot = bot
	a.bot.UserId = "bot"
	return a.bot, nil
}
func (a *translatorTestAPI) UpdateBotActive(string, bool) (*model.Bot, *model.AppError) {
	a.bot.DeleteAt = 0
	return a.bot, nil
}
func (a *translatorTestAPI) PatchBot(_ string, patch *model.BotPatch) (*model.Bot, *model.AppError) {
	a.bot.DisplayName = *patch.DisplayName
	a.bot.Description = *patch.Description
	return a.bot, nil
}
func (a *translatorTestAPI) SetProfileImage(userID string, data []byte) *model.AppError {
	a.profileID = userID
	a.profileData = append([]byte(nil), data...)
	return a.profileErr
}
func (a *translatorTestAPI) LoadPluginConfiguration(target any) error {
	*target.(*configuration) = a.config
	return nil
}
func (a *translatorTestAPI) HasPermissionTo(user string, permission *model.Permission) bool {
	return user == "system-admin" && permission == model.PermissionManageSystem
}
func (a *translatorTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.posts = append(a.posts, post)
	return post, nil
}

type translatorAutoAddTestAPI struct {
	translatorTestAPI
	members  map[[2]string]*model.ChannelMember
	addCalls [][3]string
}

func (a *translatorAutoAddTestAPI) GetChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	if userID == "bot" {
		return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
	}
	if channelID == "lookup-failure" {
		return nil, model.NewAppError("GetChannelMember", "unavailable", nil, "", http.StatusServiceUnavailable)
	}
	if member := a.members[[2]string{channelID, userID}]; member != nil {
		return member, nil
	}
	return nil, model.NewAppError("GetChannelMember", "not found", nil, "", http.StatusNotFound)
}

func (a *translatorAutoAddTestAPI) AddUserToChannel(channelID, userID, actorID string) (*model.ChannelMember, *model.AppError) {
	a.addCalls = append(a.addCalls, [3]string{channelID, userID, actorID})
	if channelID == "add-failure" {
		return nil, model.NewAppError("AddUserToChannel", "forbidden", nil, "", http.StatusForbidden)
	}
	key := [2]string{channelID, userID}
	if a.members[key] == nil {
		a.members[key] = &model.ChannelMember{ChannelId: channelID, UserId: userID, NotifyProps: model.GetDefaultChannelNotifyProps()}
	}
	return a.members[key], nil
}

func (a *translatorAutoAddTestAPI) UpdateChannelMemberNotifications(channelID, userID string, props map[string]string) (*model.ChannelMember, *model.AppError) {
	if channelID == "mute-failure" {
		return nil, model.NewAppError("UpdateChannelMemberNotifications", "unavailable", nil, "", http.StatusServiceUnavailable)
	}
	member, err := a.GetChannelMember(channelID, userID)
	if err != nil {
		return nil, err
	}
	maps.Copy(member.NotifyProps, props)
	return member, nil
}

func TestTranslatorMutesOnlyNewAutoAddedMembershipsForOptedInRows(t *testing.T) {
	api := &translatorAutoAddTestAPI{
		members: map[[2]string]*model.ChannelMember{
			{"existing", "author"}: {ChannelId: "existing", UserId: "author", NotifyProps: model.GetDefaultChannelNotifyProps()},
		},
	}
	if err := json.Unmarshal([]byte(`{
		"TranslatorBot_OnOffBool": true,
		"TranslatorBot_SystemPrompt": "system",
		"TranslatorBot_UserPrompt": "{message}",
		"TranslatorBot_Dictionary": "Hej | Hello",
		"TranslatorBot_APIKey": "test-key",
		"TranslatorBot_MistralModel": "test-model",
		"TranslatorBot_ErrorChannelID": "errors",
		"TranslatorBot_Custom_ChannelList": [
			{"name":"Mute","channel_ids":["source-muted"],"delivery":"reply",
			 "add_to_channel_ids":["existing","add-failure","lookup-failure","mute-failure","muted"],"mute_added_channels":true},
			{"name":"Default","channel_ids":["source-default"],"delivery":"reply","add_to_channel_ids":["unmuted"]}
		]
	}`), &api.config); err != nil {
		t.Fatal(err)
	}
	originalTransport := http.DefaultTransport
	http.DefaultTransport = mistralTestTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"Hello"}}]}`)),
		}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	p := &Plugin{translatorBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	for _, channelID := range []string{"source-muted", "source-default"} {
		p.MessageHasBeenPosted(nil, &model.Post{Id: channelID + "-post", ChannelId: channelID, UserId: "author", Message: "Hej"})
	}
	if want := [][3]string{
		{"add-failure", "author", "bot"}, {"lookup-failure", "author", "bot"}, {"mute-failure", "author", "bot"},
		{"muted", "author", "bot"}, {"unmuted", "author", "bot"},
	}; !slices.Equal(api.addCalls, want) {
		t.Errorf("auto-add calls = %v, want %v", api.addCalls, want)
	}
	for _, channelID := range []string{"existing", "lookup-failure", "mute-failure", "muted", "unmuted"} {
		member := api.members[[2]string{channelID, "author"}]
		if member == nil || member.IsChannelMuted() != (channelID == "muted") {
			t.Errorf("unexpected membership or mute state for %s: %+v", channelID, member)
		}
	}
	failed := map[string]bool{"add-failure": false, "lookup-failure": false, "mute-failure": false}
	replies := map[string]bool{}
	for _, post := range api.posts {
		if post.ChannelId == "errors" {
			for channelID := range failed {
				failed[channelID] = failed[channelID] || strings.Contains(post.Message, "`"+channelID+"`")
			}
		} else if post.RootId == post.ChannelId+"-post" && post.Message == "Hello" {
			replies[post.ChannelId] = true
		}
	}
	for channelID, reported := range failed {
		if !reported {
			t.Errorf("auto-add problem in %s was not reported", channelID)
		}
	}
	if !replies["source-muted"] || !replies["source-default"] {
		t.Errorf("missing translations after auto-add: %v", replies)
	}
}

func TestTranslationAuditDoesNotCopyMessageContent(t *testing.T) {
	api := &translatorTestAPI{}
	p := &Plugin{translatorBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	p.translatorAudit(&model.Post{Id: "post", ChannelId: "channel", Message: "sensitive content"}, &configuration{
		TranslatorBot_AuditChannelID: "audit", TranslatorBot_AuditLevel: "all",
	})
	if len(api.posts) != 1 || strings.Contains(api.posts[0].Message, "sensitive content") || !strings.Contains(api.posts[0].Message, "post") {
		t.Fatalf("unsafe translation audit: %+v", api.posts)
	}
	p.translatorAudit(&model.Post{Id: "post", ChannelId: "channel"}, &configuration{TranslatorBot_AuditChannelID: "audit"})
	if len(api.posts) != 1 {
		t.Fatalf("translation audit was written with the default level: %+v", api.posts)
	}
}

func TestTranslatorBotOwnership(t *testing.T) {
	for _, tc := range []struct {
		name    string
		user    *model.User
		bot     *model.Bot
		wantErr bool
	}{
		{name: "new"},
		{name: "existing", user: &model.User{Id: "bot", IsBot: true}, bot: &model.Bot{UserId: "bot", OwnerId: "translator"}},
		{name: "inactive", user: &model.User{Id: "bot", IsBot: true}, bot: &model.Bot{UserId: "bot", OwnerId: "translator", DeleteAt: 1}},
		{name: "foreign", user: &model.User{Id: "bot", IsBot: true}, bot: &model.Bot{UserId: "bot", OwnerId: "other"}},
		{name: "foreign inactive", user: &model.User{Id: "bot", IsBot: true}, bot: &model.Bot{UserId: "bot", OwnerId: "other", DeleteAt: 1}, wantErr: true},
		{name: "human", user: &model.User{Id: "bot"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &translatorTestAPI{user: tc.user, bot: tc.bot}
			p := &Plugin{}
			p.SetAPI(api)
			err := p.OnActivate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("activate: %v", err)
			}
			if !tc.wantErr && (p.translatorBot.UserId != "bot" || api.bot.DeleteAt != 0) {
				t.Fatalf("bot not ready: %+v", api.bot)
			}
			if !tc.wantErr && tc.name != "foreign" && (api.profileID != "bot" || !bytes.Equal(api.profileData, assets.TranslatorBotProfilePicture)) {
				t.Fatal("translator bot profile image was not set")
			}
			if tc.name == "foreign" && api.profileID != "" {
				t.Fatal("foreign bot profile image was modified")
			}
			if tc.name == "foreign inactive" && api.bot.DeleteAt != 1 {
				t.Fatal("foreign bot was reactivated")
			}
		})
	}
}

func TestTranslatorBotProfileImageFailurePreventsActivation(t *testing.T) {
	api := &translatorTestAPI{profileErr: model.NewAppError("SetProfileImage", "failed", nil, "", http.StatusInternalServerError)}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnActivate(); err == nil || !strings.Contains(err.Error(), "set translator bot profile image") {
		t.Fatalf("profile image failure was not reported: %v", err)
	}
}

func TestTranslatorConfigurationValidation(t *testing.T) {
	api := &translatorTestAPI{config: configuration{
		TranslatorBot_OnOffBool:          true,
		TranslatorBot_Custom_ChannelList: []translatorChannel{{Name: "Default", ChannelIDs: []string{"channel"}, Delivery: "reply"}},
	}}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	api.config.TranslatorBot_Custom_ChannelList[0].ChannelIDs[0] = "changed"
	if got := p.getConfiguration().TranslatorBot_Custom_ChannelList[0].ChannelIDs[0]; got != "channel" {
		t.Fatalf("configuration was mutated: %s", got)
	}
	api.config.TranslatorBot_Custom_ChannelList[0].Delivery = "invalid"
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("invalid configuration accepted")
	}
	if p.getConfiguration().TranslatorBot_Custom_ChannelList[0].Delivery != "reply" {
		t.Fatal("invalid configuration replaced active configuration")
	}
}

func TestTranslatorConfigurationRequiresNamedNonOverlappingChannels(t *testing.T) {
	for _, channels := range [][]translatorChannel{
		{{ChannelIDs: []string{"channel"}, Delivery: "reply"}},
		{
			{Name: "first", ChannelIDs: []string{"channel"}, Delivery: "reply"},
			{Name: "second", ChannelIDs: []string{"channel", "other"}, Delivery: "reply"},
		},
	} {
		if err := validateTranslatorConfiguration(&configuration{TranslatorBot_Custom_ChannelList: channels}); err == nil {
			t.Errorf("accepted invalid translator channels: %+v", channels)
		}
	}
}

func TestMistralModelsConsoleAuthorization(t *testing.T) {
	p := &Plugin{}
	p.SetAPI(&translatorTestAPI{})
	for _, tc := range []struct {
		user, method string
		status       int
	}{
		{"", http.MethodGet, http.StatusUnauthorized},
		{"member", http.MethodGet, http.StatusForbidden},
		{"system-admin", http.MethodPost, http.StatusMethodNotAllowed},
		{"system-admin", http.MethodGet, http.StatusBadGateway},
	} {
		r := httptest.NewRequest(tc.method, "/mistral/models", nil)
		r.Header.Set("Mattermost-User-Id", tc.user)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("user %q: status=%d, body=%s", tc.user, w.Code, w.Body)
		}
	}
}

type translatorEditRaceAPI struct {
	*translatorTestAPI
	snapshots []*model.Post
	getCalls  int
	updated   []*model.Post
	notices   map[string]*model.Post
	removed   bool
	readError *model.AppError
}

func (a *translatorEditRaceAPI) GetChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
}
func (a *translatorEditRaceAPI) GetReactions(string) ([]*model.Reaction, *model.AppError) {
	return nil, nil
}
func (a *translatorEditRaceAPI) AddReaction(r *model.Reaction) (*model.Reaction, *model.AppError) {
	return r, nil
}
func (a *translatorEditRaceAPI) RemoveReaction(*model.Reaction) *model.AppError {
	a.removed = true
	return nil
}
func (a *translatorEditRaceAPI) GetPost(string) (*model.Post, *model.AppError) {
	snapshot := a.snapshots[a.getCalls]
	a.getCalls++
	if a.getCalls == 2 && a.readError != nil {
		return nil, a.readError
	}
	if snapshot == nil {
		return nil, model.NewAppError("GetPost", "not found", nil, "", http.StatusNotFound)
	}
	return snapshot.Clone(), nil
}
func (a *translatorEditRaceAPI) UpdatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.updated = append(a.updated, post)
	return post, nil
}
func (a *translatorEditRaceAPI) GetDirectChannel(string, string) (*model.Channel, *model.AppError) {
	return &model.Channel{Id: "dm"}, nil
}
func (a *translatorEditRaceAPI) SendEphemeralPost(userID string, post *model.Post) *model.Post {
	a.notices[userID] = post
	return post
}
func (a *translatorEditRaceAPI) GetConfig() *model.Config { return nil }

func TestReactionTranslationDoesNotOverwriteConcurrentEdit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Hello"}}]}`))
	}))
	defer server.Close()
	originalTransport := http.DefaultTransport
	http.DefaultTransport = mistralTestTransport(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme = "http"
		r.URL.Host = strings.TrimPrefix(server.URL, "http://")
		return originalTransport.RoundTrip(r)
	})
	t.Cleanup(func() { http.DefaultTransport = originalTransport })

	original := &model.Post{Id: model.NewId(), ChannelId: "channel", UserId: "author", Message: "Hej", UpdateAt: 1}
	edited := original.Clone()
	edited.Message, edited.EditAt, edited.UpdateAt = "Hej då", 2, 2
	deleted := original.Clone()
	deleted.DeleteAt = 2
	reacted := original.Clone()
	reacted.UpdateAt = 2
	for _, test := range []struct {
		name      string
		current   *model.Post
		update    bool
		readError *model.AppError
	}{
		{name: "unchanged", current: original, update: true},
		{name: "another reaction", current: reacted, update: true},
		{name: "edited", current: edited},
		{name: "deleted", current: deleted},
		{name: "missing"},
		{name: "read failure", readError: model.NewAppError("GetPost", "unavailable", nil, "", http.StatusServiceUnavailable)},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &Plugin{translatorBot: model.Bot{UserId: "bot"}, configuration: &configuration{
				TranslatorBot_OnOffBool: true, TranslatorBot_APIKey: "key", TranslatorBot_MistralModel: mistral.ModelSettings{ID: "test-model"},
				TranslatorBot_SystemPrompt: "system", TranslatorBot_UserPrompt: "{message}", TranslatorBot_Dictionary: "a = b",
			}}
			api := &translatorEditRaceAPI{translatorTestAPI: &translatorTestAPI{}, snapshots: []*model.Post{original, test.current}, notices: map[string]*model.Post{}, readError: test.readError}
			p.SetAPI(api)
			p.ReactionHasBeenAdded(nil, &model.Reaction{UserId: "reactor", ChannelId: "channel", PostId: original.Id, EmojiName: "english"})
			if !test.update {
				if len(api.updated) != 0 || api.notices["reactor"] == nil || !api.removed {
					t.Fatalf("stale translation applied or user not informed: updated=%v notices=%v removed=%t", api.updated, api.notices, api.removed)
				}
				if test.readError != nil && !strings.Contains(api.notices["reactor"].Message, "Could not check") {
					t.Fatalf("lookup failure was not reported accurately: %s", api.notices["reactor"].Message)
				}
				return
			}
			if len(api.updated) != 1 || api.removed || len(api.notices) != 0 {
				t.Fatalf("translation not applied: updated=%v notices=%v removed=%t", api.updated, api.notices, api.removed)
			}
			if got := api.updated[0]; !strings.HasPrefix(got.Message, test.current.Message+"\n\n") ||
				!strings.Contains(got.Message, "> Hello") || got.UpdateAt != test.current.UpdateAt {
				t.Fatalf("update did not extend the current post: %+v", got)
			}
		})
	}
}

func TestDashboardStatusIsAdminOnlyAndReportsInvalidConfiguration(t *testing.T) {
	api := &translatorTestAPI{config: configuration{
		TranslatorBot_OnOffBool:          true,
		TranslatorBot_Custom_ChannelList: []translatorChannel{{Name: "Default", ChannelIDs: []string{"channel"}, Delivery: "invalid"}},
	}}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("invalid configuration accepted")
	}
	request := func(user string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/admin/status", nil)
		r.Header.Set("Mattermost-User-Id", user)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		return w
	}
	if code := request("member").Code; code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d", code)
	}
	var body struct {
		Items []struct{ Label, Level string } `json:"items"`
	}
	if err := json.NewDecoder(request("system-admin").Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) == 0 || body.Items[0].Label != "Configuration" || body.Items[0].Level != "error" {
		t.Fatalf("status = %+v", body.Items)
	}
}
