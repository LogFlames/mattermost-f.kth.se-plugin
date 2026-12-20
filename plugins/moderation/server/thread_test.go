package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/threadlocking"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

var (
	rootID  = strings.Repeat("a", 26)
	replyID = strings.Repeat("b", 26)
)

type threadTestAPI struct {
	plugin.API
	posts         map[string]*model.Post
	reactions     []*model.Reaction
	lookupErr     *model.AppError
	removeErr     *model.AppError
	emojiErr      *model.AppError
	admin         bool
	canRead       bool
	notifications []*model.Post
	logs          []string
	adds          int
}

type threadConfigTestAPI struct {
	plugin.API
	bots        map[string]*model.Bot
	profileID   string
	profileData []byte
	profileErr  *model.AppError
	enabled     bool
	emojiErr    *model.AppError
	emoji       string
	commands    []string
}

func (a *threadConfigTestAPI) GetPluginID() string {
	return "se.fysiksektionen.mattermost.moderation"
}
func (a *threadConfigTestAPI) RegisterCommand(command *model.Command) error {
	a.commands = append(a.commands, command.Trigger)
	return nil
}
func (a *threadConfigTestAPI) KVSetWithOptions(string, []byte, model.PluginKVSetOptions) (bool, *model.AppError) {
	return true, nil
}
func (a *threadConfigTestAPI) GetUserByUsername(username string) (*model.User, *model.AppError) {
	if account := a.bots[username]; account != nil {
		return &model.User{Id: username, IsBot: true}, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *threadConfigTestAPI) GetBot(id string, _ bool) (*model.Bot, *model.AppError) {
	return a.bots[id], nil
}
func (a *threadConfigTestAPI) CreateBot(account *model.Bot) (*model.Bot, *model.AppError) {
	account.UserId = account.Username
	account.OwnerId = a.GetPluginID()
	a.bots[account.Username] = account
	return account, nil
}
func (a *threadConfigTestAPI) PatchBot(id string, patch *model.BotPatch) (*model.Bot, *model.AppError) {
	account := a.bots[id]
	account.DisplayName = *patch.DisplayName
	account.Description = *patch.Description
	return account, nil
}
func (a *threadConfigTestAPI) SetProfileImage(userID string, data []byte) *model.AppError {
	a.profileID = userID
	a.profileData = append([]byte(nil), data...)
	return a.profileErr
}
func (a *threadConfigTestAPI) LoadPluginConfiguration(out any) error {
	out.(*configuration).ThreadLockingEnabled = a.enabled
	return nil
}
func (a *threadConfigTestAPI) GetEmojiByName(name string) (*model.Emoji, *model.AppError) {
	a.emoji = name
	if a.emojiErr != nil {
		return nil, a.emojiErr
	}
	return &model.Emoji{Name: name}, nil
}
func (a *threadConfigTestAPI) LogError(string, ...any) {}

func TestThreadFeatureConfigurationSetsUpBot(t *testing.T) {
	api := &threadConfigTestAPI{
		bots:    map[string]*model.Bot{},
		enabled: true,
	}
	p := &Plugin{pluginBot: model.Bot{UserId: "bot"}, configuration: &configuration{}}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err != nil || !p.getConfiguration().ThreadLockingEnabled {
		t.Fatalf("could not enable thread locking: %v", err)
	}
	account := api.bots["f.kth.se-thread-locked-bot"]
	image, err := os.ReadFile("../assets/thread-locked-thin-128x128.png")
	if err != nil {
		t.Fatal(err)
	}
	if account == nil || account.DisplayName != "Thread Locked" || account.OwnerId != api.GetPluginID() ||
		p.getThreadBotID() != account.UserId || api.profileID != account.UserId || !bytes.Equal(api.profileData, image) {
		t.Fatalf("thread bot or profile image not configured: account=%+v profile_id=%s", account, api.profileID)
	}
	api.enabled = false
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	api.enabled = true
	api.profileErr = model.NewAppError("SetProfileImage", "failed", nil, "", http.StatusInternalServerError)
	if err := p.OnConfigurationChange(); err == nil || p.getConfiguration().ThreadLockingEnabled {
		t.Fatal("profile image failure did not prevent enabling thread locking")
	}
}

func TestExistingThreadBotIsReusedWithoutModification(t *testing.T) {
	api := &threadConfigTestAPI{
		bots: map[string]*model.Bot{
			"f.kth.se-thread-locked-bot": {
				UserId: "f.kth.se-thread-locked-bot", OwnerId: "legacy-plugin", DisplayName: "Thread Locked",
			},
		},
		enabled: true,
	}
	p := &Plugin{pluginBot: model.Bot{UserId: "moderation-bot"}}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatalf("enable thread locking with existing bot: %v", err)
	}
	account := api.bots["f.kth.se-thread-locked-bot"]
	if p.getThreadBotID() != account.UserId || account.OwnerId != "legacy-plugin" ||
		account.DisplayName != "Thread Locked" || api.profileID != "" {
		t.Fatalf("existing bot was not safely reused: account=%+v profile_id=%s", account, api.profileID)
	}
}

func (a *threadTestAPI) GetPost(id string) (*model.Post, *model.AppError) {
	if p := a.posts[id]; p != nil {
		return p, nil
	}
	return nil, model.NewAppError("GetPost", "missing", nil, "", http.StatusNotFound)
}
func (a *threadTestAPI) GetReactions(string) ([]*model.Reaction, *model.AppError) {
	if a.lookupErr != nil {
		return nil, a.lookupErr
	}
	return append([]*model.Reaction(nil), a.reactions...), nil
}
func (a *threadTestAPI) GetEmojiByName(name string) (*model.Emoji, *model.AppError) {
	if a.emojiErr != nil {
		return nil, a.emojiErr
	}
	return &model.Emoji{Name: name}, nil
}
func (a *threadTestAPI) AddReaction(r *model.Reaction) (*model.Reaction, *model.AppError) {
	a.adds++
	a.reactions = append(a.reactions, r)
	return r, nil
}
func (a *threadTestAPI) RemoveReaction(r *model.Reaction) *model.AppError {
	if a.removeErr != nil {
		return a.removeErr
	}
	for i, existing := range a.reactions {
		if existing.UserId == r.UserId && existing.PostId == r.PostId && existing.EmojiName == r.EmojiName {
			a.reactions = append(a.reactions[:i], a.reactions[i+1:]...)
			break
		}
	}
	return nil
}
func (a *threadTestAPI) HasPermissionTo(string, *model.Permission) bool { return a.admin }
func (a *threadTestAPI) HasPermissionToChannel(string, string, *model.Permission) bool {
	return a.canRead
}
func (a *threadTestAPI) SendEphemeralPost(_ string, post *model.Post) *model.Post {
	a.notifications = append(a.notifications, post)
	return post
}
func (a *threadTestAPI) LogError(message string, _ ...any) { a.logs = append(a.logs, message) }

func newThreadTest() (*Plugin, *threadTestAPI) {
	api := &threadTestAPI{
		posts: map[string]*model.Post{
			rootID:  {Id: rootID, ChannelId: "channel"},
			replyID: {Id: replyID, RootId: rootID, ChannelId: "channel"},
		},
	}
	p := &Plugin{
		configuration: &configuration{ThreadLockingEnabled: true},
		pluginBot:     model.Bot{UserId: "bot"},
		threadBot:     model.Bot{UserId: "thread-bot"},
	}
	p.SetAPI(api)
	return p, api
}

func TestThreadReplyEnforcement(t *testing.T) {
	p, api := newThreadTest()
	p.configuration.ErrorChannelID = "channel"
	post := &model.Post{UserId: "user", ChannelId: "channel", RootId: rootID, Message: "reply"}
	api.reactions = []*model.Reaction{{EmojiName: threadLockedEmoji, UserId: "someone"}}
	if result, reason := p.MessageWillBePosted(nil, post); result != nil || reason == "" || len(api.notifications) != 1 || api.notifications[0].RootId != rootID || api.notifications[0].UserId != "thread-bot" {
		t.Fatalf("locked reply: result=%v reason=%q notifications=%v", result, reason, api.notifications)
	}
	if result, reason := p.MessageWillBeUpdated(nil, post, nil); result != post || reason != "" {
		t.Fatalf("existing reply edit rejected: %q", reason)
	}
	p.configuration.ErrorChannelID = ""
	api.lookupErr = model.NewAppError("GetReactions", "failed", nil, "", http.StatusInternalServerError)
	if result, reason := p.MessageWillBePosted(nil, post); result != post || reason != "" || len(api.logs) == 0 {
		t.Fatalf("lookup should fail open and report: result=%v reason=%q logs=%v", result, reason, api.logs)
	}
	p.configuration.ThreadLockingEnabled = false
	api.logs = nil
	if result, reason := p.MessageWillBePosted(nil, post); result != post || reason != "" || len(api.logs) != 0 {
		t.Fatal("disabled feature performed a check")
	}
}

func TestReservedReaction(t *testing.T) {
	p, api := newThreadTest()
	reaction := &model.Reaction{UserId: "user", PostId: rootID, ChannelId: "channel", EmojiName: threadLockedEmoji}
	api.reactions = []*model.Reaction{reaction}
	p.ReactionHasBeenAdded(nil, reaction)
	if len(api.reactions) != 0 || len(api.notifications) != 1 || api.notifications[0].UserId != "bot" {
		t.Fatal("unauthorized reaction was not removed and reported")
	}
	botReaction := &model.Reaction{UserId: "thread-bot", PostId: rootID, ChannelId: "channel", EmojiName: threadLockedEmoji}
	api.reactions = []*model.Reaction{botReaction}
	p.ReactionHasBeenAdded(nil, botReaction)
	if len(api.reactions) != 1 || len(api.notifications) != 1 {
		t.Fatal("bot reaction should be retained")
	}
	api.removeErr = model.NewAppError("RemoveReaction", "failed", nil, "", 500)
	p.ReactionHasBeenAdded(nil, reaction)
	if len(api.logs) == 0 || !strings.Contains(api.notifications[1].Message, "could not be removed") {
		t.Fatal("removal failure was not reported")
	}
	p.configuration.ThreadLockingEnabled = false
	p.ReactionHasBeenAdded(nil, reaction)
	if len(api.notifications) != 2 {
		t.Fatal("disabled feature handled reaction")
	}
}

func TestMentionLockReactionIsReserved(t *testing.T) {
	p, api := newThreadTest()
	reaction := &model.Reaction{UserId: "user", PostId: rootID, ChannelId: "channel", EmojiName: threadMentionLockedEmoji}
	api.reactions = []*model.Reaction{reaction}
	p.ReactionHasBeenAdded(nil, reaction)
	if len(api.reactions) != 0 || len(api.notifications) != 1 || !strings.Contains(api.notifications[0].Message, threadMentionLockedEmoji) {
		t.Fatal("unauthorized mention-lock reaction was not removed and reported")
	}
}

func TestThreadCommand(t *testing.T) {
	p, api := newThreadTest()
	args := &model.CommandArgs{UserId: "admin", ChannelId: "channel", RootId: rootID, Command: "/thread lock"}
	response, _ := p.ExecuteCommand(nil, args)
	if !strings.Contains(response.Text, "administrators") || api.adds != 0 {
		t.Fatal("non-admin was allowed")
	}
	api.admin, api.canRead = true, true
	response, _ = p.ExecuteCommand(nil, args)
	if response.ResponseType != model.CommandResponseTypeEphemeral || response.Text != "" || api.adds != 1 || len(api.reactions) != 1 || api.reactions[0].UserId != "thread-bot" ||
		len(api.notifications) != 1 || api.notifications[0].UserId != "thread-bot" || api.notifications[0].Message != "Thread is locked." || api.notifications[0].RootId != rootID {
		t.Fatal("lock command did not add bot reaction")
	}
	p.ExecuteCommand(nil, args)
	if api.adds != 1 {
		t.Fatal("lock was not idempotent")
	}
	args.Command = "/thread unlock " + replyID
	response, _ = p.ExecuteCommand(nil, args)
	if !strings.Contains(response.Text, "unlocked") || len(api.reactions) != 0 {
		t.Fatal("unlock did not resolve reply to root")
	}
	api.canRead = false
	args.Command = "/thread lock " + replyID
	response, _ = p.ExecuteCommand(nil, args)
	if !strings.Contains(response.Text, "cannot access") || api.adds != 1 || len(api.reactions) != 0 {
		t.Fatal("inaccessible thread was modified")
	}
}

func TestMentionOnlyThreadLock(t *testing.T) {
	p, api := newThreadTest()
	api.admin, api.canRead = true, true
	args := &model.CommandArgs{UserId: "admin", ChannelId: "channel", RootId: rootID, Command: "/thread lock-but-allow-channel"}
	response, _ := p.ExecuteCommand(nil, args)
	if response.Text != "" || len(api.notifications) != 1 || api.notifications[0].UserId != "thread-bot" ||
		!strings.Contains(api.notifications[0].Message, "@channel") || len(api.reactions) != 1 || api.reactions[0].EmojiName != threadMentionLockedEmoji {
		t.Fatalf("mention lock was not set: %s %+v", response.Text, api.reactions)
	}
	for _, tc := range []struct {
		message string
		blocked bool
	}{
		{"ordinary reply", true},
		{"`@channel`", true},
		{"@channel update", false},
		{"@all update", false},
		{"@here update", false},
	} {
		post := &model.Post{UserId: "user", ChannelId: "channel", RootId: rootID, Message: tc.message}
		if got := p.checkThreadLocked(post) != ""; got != tc.blocked {
			t.Errorf("%q: blocked=%t, want %t", tc.message, got, tc.blocked)
		}
	}
	args.Command = "/thread lock"
	p.ExecuteCommand(nil, args)
	if len(api.reactions) != 1 || api.reactions[0].EmojiName != threadLockedEmoji {
		t.Fatalf("full lock did not replace mention lock: %+v", api.reactions)
	}
	api.reactions = append(api.reactions, &model.Reaction{UserId: "thread-bot", PostId: rootID, EmojiName: threadMentionLockedEmoji})
	if reason := p.checkThreadLocked(&model.Post{UserId: "user", ChannelId: "channel", RootId: rootID, Message: "@channel"}); reason == "" {
		t.Fatal("mention bypassed full lock when both markers were present")
	}
	api.reactions = api.reactions[:1]
	if changed, err := p.setThreadLockMode(api.posts[rootID], threadMentionLockedEmoji, true); err != nil || changed || api.reactions[0].EmojiName != threadLockedEmoji {
		t.Fatalf("automatic mention lock replaced full lock: changed=%t err=%v", changed, err)
	}
	args.Command = "/thread lock-but-allow-channel"
	p.ExecuteCommand(nil, args)
	if len(api.reactions) != 1 || api.reactions[0].EmojiName != threadMentionLockedEmoji {
		t.Fatalf("admin could not replace full lock: %+v", api.reactions)
	}
	args.Command = "/thread unlock"
	p.ExecuteCommand(nil, args)
	if len(api.reactions) != 0 {
		t.Fatalf("unlock left a reaction: %+v", api.reactions)
	}
}

func TestMentionLockRequiresEmojiBeforeChangingFullLock(t *testing.T) {
	p, api := newThreadTest()
	api.admin, api.canRead = true, true
	api.reactions = []*model.Reaction{{UserId: "thread-bot", PostId: rootID, EmojiName: threadLockedEmoji}}
	api.emojiErr = model.NewAppError("GetEmojiByName", "missing", nil, "", http.StatusNotFound)
	response, _ := p.ExecuteCommand(nil, &model.CommandArgs{
		UserId: "admin", ChannelId: "channel", RootId: rootID, Command: "/thread lock-but-allow-channel",
	})
	if !strings.Contains(response.Text, threadMentionLockedEmoji) || len(api.logs) == 0 || len(api.reactions) != 1 || api.reactions[0].EmojiName != threadLockedEmoji {
		t.Fatalf("missing emoji did not preserve the full lock: response=%q reactions=%+v", response.Text, api.reactions)
	}
}

func TestFullLockRequiresEmojiBeforeChangingMentionLock(t *testing.T) {
	p, api := newThreadTest()
	api.reactions = []*model.Reaction{{UserId: "thread-bot", PostId: rootID, EmojiName: threadMentionLockedEmoji}}
	api.emojiErr = model.NewAppError("GetEmojiByName", "missing", nil, "", http.StatusNotFound)
	changed, err := p.setThreadLocked(api.posts[rootID], true)
	if err == nil || changed || api.adds != 0 || len(api.reactions) != 1 || api.reactions[0].EmojiName != threadMentionLockedEmoji {
		t.Fatalf("missing emoji did not preserve the mention lock: changed=%t err=%v reactions=%+v", changed, err, api.reactions)
	}
}

func TestThreadUnblockPartialFailure(t *testing.T) {
	p, api := newThreadTest()
	api.reactions = []*model.Reaction{{UserId: "thread-bot", PostId: rootID, EmojiName: threadLockedEmoji}}
	api.removeErr = model.NewAppError("RemoveReaction", "failed", nil, "", 500)
	_, err := p.setThreadLocked(api.posts[rootID], false)
	if err == nil || !strings.Contains(err.Error(), "partial") || len(api.reactions) != 1 {
		t.Fatal("removal failure was not surfaced")
	}
}

func TestThreadContractRejectsUntrustedCaller(t *testing.T) {
	p, _ := newThreadTest()
	for _, caller := range []string{"", "se.example.plugin", "com.mattermost.server"} {
		r := httptest.NewRequest(http.MethodPost, threadlocking.Path, bytes.NewBufferString(`{}`))
		r.Header.Set("Mattermost-Plugin-ID", caller)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("caller %q: status %d", caller, w.Code)
		}
	}
}

func TestThreadContractValidationAndOperation(t *testing.T) {
	p, api := newThreadTest()
	for _, body := range []string{
		`{}`, `{"version":2,"post_id":"` + rootID + `"}`,
		`{"version":1,"post_id":"` + rootID + `","blocked":true}`,
		`{"version":2,"post_id":"` + rootID + `","locked":true,"extra":1}`,
		`{"version":2,"post_id":"` + rootID + `","locked":true} {}`,
	} {
		w := httptest.NewRecorder()
		p.serveThreadContract(w, httptest.NewRequest(http.MethodPost, threadlocking.Path, strings.NewReader(body)), "se.example.plugin")
		if w.Code != http.StatusBadRequest || api.adds != 0 {
			t.Fatalf("invalid request accepted: %s (%d)", body, w.Code)
		}

	}
	body := `{"version":2,"post_id":"` + replyID + `","locked":true}`
	w := httptest.NewRecorder()
	p.serveThreadContract(w, httptest.NewRequest(http.MethodPost, threadlocking.Path, strings.NewReader(body)), "se.example.plugin")
	if w.Code != http.StatusOK || api.adds != 1 || !strings.Contains(w.Body.String(), rootID) {
		t.Fatalf("contract operation: status %d body %s", w.Code, w.Body.String())
	}
	p.configuration.ThreadLockingEnabled = false
	w = httptest.NewRecorder()
	p.serveThreadContract(w, httptest.NewRequest(http.MethodPost, threadlocking.Path, strings.NewReader(body)), "se.example.plugin")
	if w.Code != http.StatusServiceUnavailable || api.adds != 1 {
		t.Fatal("disabled feature handled request")
	}
}

func TestThreadContractFullLockReplacesMentionLock(t *testing.T) {
	p, api := newThreadTest()
	api.reactions = []*model.Reaction{{UserId: "thread-bot", PostId: rootID, EmojiName: threadMentionLockedEmoji}}
	body := `{"version":2,"post_id":"` + rootID + `","locked":true}`
	w := httptest.NewRecorder()
	p.serveThreadContract(w, httptest.NewRequest(http.MethodPost, threadlocking.Path, strings.NewReader(body)), "se.example.plugin")
	if w.Code != http.StatusOK || len(api.reactions) != 1 || api.reactions[0].EmojiName != threadLockedEmoji {
		t.Fatalf("contract did not set a full lock: status=%d reactions=%+v", w.Code, api.reactions)
	}
	if reason := p.checkThreadLocked(&model.Post{UserId: "user", ChannelId: "channel", RootId: rootID, Message: "@channel"}); reason == "" {
		t.Fatal("contract full lock allowed a mention reply")
	}
}
