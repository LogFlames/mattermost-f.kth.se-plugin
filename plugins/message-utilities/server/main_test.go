package main

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type messageTestAPI struct {
	plugin.API
	reactionCalls int
	reactionErr   *model.AppError
	reactions     []*model.Reaction
	userErr       *model.AppError
	failedUserID  string
	missingUser   bool
	errors        []string
	posts         []*model.Post
}

type messageBotTestAPI struct {
	plugin.API
	bots        map[string]*model.Bot
	profileID   string
	profileData []byte
	profileErr  *model.AppError
}

func (a *messageBotTestAPI) GetPluginID() string                  { return "message-utilities" }
func (a *messageBotTestAPI) LogError(string, ...any)              {}
func (a *messageBotTestAPI) RegisterCommand(*model.Command) error { return nil }
func (a *messageBotTestAPI) KVSetWithOptions(string, []byte, model.PluginKVSetOptions) (bool, *model.AppError) {
	return true, nil
}
func (a *messageBotTestAPI) GetUserByUsername(username string) (*model.User, *model.AppError) {
	if account := a.bots[username]; account != nil {
		return &model.User{Id: username, IsBot: true}, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *messageBotTestAPI) GetBot(id string, _ bool) (*model.Bot, *model.AppError) {
	return a.bots[id], nil
}
func (a *messageBotTestAPI) CreateBot(account *model.Bot) (*model.Bot, *model.AppError) {
	account.UserId = account.Username
	a.bots[account.Username] = account
	return account, nil
}
func (a *messageBotTestAPI) PatchBot(id string, patch *model.BotPatch) (*model.Bot, *model.AppError) {
	account := a.bots[id]
	account.DisplayName = *patch.DisplayName
	account.Description = *patch.Description
	return account, nil
}
func (a *messageBotTestAPI) SetProfileImage(userID string, data []byte) *model.AppError {
	a.profileID = userID
	a.profileData = append([]byte(nil), data...)
	return a.profileErr
}
func (a *messageBotTestAPI) GetEmojiByName(name string) (*model.Emoji, *model.AppError) {
	return &model.Emoji{Name: name}, nil
}

func TestActivationWithExistingBots(t *testing.T) {
	for _, tc := range []struct {
		name          string
		serviceOwner  string
		reactionOwner string
		wantErr       bool
	}{
		{name: "user owned reactions", serviceOwner: "message-utilities", reactionOwner: "user"},
		{name: "other plugin reactions", serviceOwner: "message-utilities", reactionOwner: "old-plugin"},
		{name: "foreign service bot rejected", serviceOwner: "user", reactionOwner: "user", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &messageBotTestAPI{bots: map[string]*model.Bot{
				"f.kth.se-messages-bot": {UserId: "f.kth.se-messages-bot", OwnerId: tc.serviceOwner},
				"reactions":             {UserId: "reactions", OwnerId: tc.reactionOwner, DisplayName: "unchanged"},
			}}
			p := &Plugin{}
			p.SetAPI(api)
			err := p.OnActivate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("activate: %v", err)
			}
			if api.bots["reactions"].OwnerId != tc.reactionOwner || api.bots["reactions"].DisplayName != "unchanged" {
				t.Fatal("foreign reactions bot was modified")
			}
			if api.bots["f.kth.se-thread-blocked-bot"] != nil || api.profileID != "" {
				t.Fatal("disabled thread blocking initialized its bot")
			}
		})
	}
}

func TestActivationInitializesThreadBotWhenEnabled(t *testing.T) {
	for _, profileFailure := range []bool{false, true} {
		api := &messageBotTestAPI{bots: map[string]*model.Bot{}}
		if profileFailure {
			api.profileErr = model.NewAppError("SetProfileImage", "failed", nil, "", http.StatusInternalServerError)
		}
		p := &Plugin{configuration: &configuration{ThreadBlockingEnabled: true}}
		p.SetAPI(api)
		err := p.OnActivate()
		if (err != nil) != profileFailure {
			t.Fatalf("profileFailure=%v: activate: %v", profileFailure, err)
		}
		if !profileFailure && (p.getThreadBotID() != "f.kth.se-thread-blocked-bot" || api.profileID != p.getThreadBotID()) {
			t.Fatalf("thread bot not initialized: %+v", api.bots)
		}
	}
}

func (a *messageTestAPI) GetReactions(string) ([]*model.Reaction, *model.AppError) {
	a.reactionCalls++
	if a.reactionErr != nil {
		return nil, a.reactionErr
	}
	if a.reactions != nil {
		return a.reactions, nil
	}
	return []*model.Reaction{{UserId: "user"}}, nil
}
func (a *messageTestAPI) GetUser(id string) (*model.User, *model.AppError) {
	if a.userErr != nil && (a.failedUserID == "" || a.failedUserID == id) {
		return nil, a.userErr
	}
	if a.missingUser {
		return nil, nil
	}
	return &model.User{Username: "alice"}, nil
}
func (a *messageTestAPI) LogDebug(string, ...any) {}
func (a *messageTestAPI) LogError(message string, fields ...any) {
	a.errors = append(a.errors, fmt.Sprint(message, fields))
}
func (a *messageTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.posts = append(a.posts, post)
	return post, nil
}

func TestReactionFailuresAreReported(t *testing.T) {
	for _, tc := range []struct {
		name        string
		reactionErr *model.AppError
		userErr     *model.AppError
		missingUser bool
		want        string
	}{
		{name: "reaction lookup", reactionErr: model.NewAppError("reactions", "failed", nil, "sensitive detail", 500), want: "Could not load reactions"},
		{name: "user lookup", userErr: model.NewAppError("user", "failed", nil, "sensitive detail", 500), want: "Could not resolve reactor"},
		{name: "missing user", missingUser: true, want: "Could not resolve reactor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &messageTestAPI{reactionErr: tc.reactionErr, userErr: tc.userErr, missingUser: tc.missingUser}
			p := &Plugin{configuration: &configuration{Reactions_OnOffBool: true, ErrorChannelID: "errors"}, pluginBot: model.Bot{UserId: "bot"}}
			p.SetAPI(api)
			post := &model.Post{Id: "post", ChannelId: "channel", RootId: "root", Message: "@reactions hello"}
			result, reason := p.FilterPost(post)
			if result != post || result.Message != "@reactions hello" || reason != "" {
				t.Fatalf("unexpected result=%+v reason=%q", result, reason)
			}
			if len(api.errors) != 1 || !strings.Contains(api.errors[0], tc.want) || len(api.posts) != 1 || !strings.Contains(api.posts[0].Message, tc.want) || strings.Contains(api.posts[0].Message, "sensitive detail") {
				t.Fatalf("errors=%v posts=%v", api.errors, api.posts)
			}
		})
	}
}

func TestReactionUserLookupFailureKeepsOtherMentions(t *testing.T) {
	api := &messageTestAPI{
		reactions:    []*model.Reaction{{UserId: "good"}, {UserId: "bad"}},
		userErr:      model.NewAppError("user", "failed", nil, "lookup failed", 500),
		failedUserID: "bad",
	}
	p := &Plugin{configuration: &configuration{Reactions_OnOffBool: true}}
	p.SetAPI(api)
	post := &model.Post{ChannelId: "channel", RootId: "root", Message: "@reactions hello"}
	result, reason := p.FilterPost(post)
	if reason != "" || !strings.Contains(result.Message, "@alice") || !strings.HasSuffix(result.Message, " hello") || len(api.errors) != 1 {
		t.Fatalf("result=%+v reason=%q errors=%v", result, reason, api.errors)
	}
}

func TestReportingChannelsRemainExcludedFromMessageFilters(t *testing.T) {
	api := &messageTestAPI{}
	p := &Plugin{configuration: &configuration{Reactions_OnOffBool: true, ErrorChannelID: "errors", AuditChannelID: "audit"}}
	p.SetAPI(api)
	for _, channel := range []string{"errors", "audit", "ordinary"} {
		post := &model.Post{ChannelId: channel, RootId: "root", Message: "@reactions"}
		result, _ := p.FilterPost(post)
		if got := strings.Contains(result.Message, "@alice"); got != (channel == "ordinary") {
			t.Fatalf("channel %s: message=%q", channel, result.Message)
		}
	}
}

func TestMessageFilterOrder(t *testing.T) {
	api := &messageTestAPI{}
	p := &Plugin{configuration: &configuration{
		ConvertToTextEmojies: true, JoinLeaveFree_OnOffBool: true, Reactions_OnOffBool: true,
	}}
	p.SetAPI(api)
	p.emojiRegexes = p.compileEmojiRegexes()
	p.joinLeaveFreeChannelIDs = map[string]bool{"channel": true}

	post := &model.Post{ChannelId: "channel", RootId: "root", Type: "system_join_channel", Message: "@reactions :)"}
	if result, reason := p.MessageWillBePosted(nil, post); result != nil || reason == "" || api.reactionCalls != 0 {
		t.Fatalf("join filter did not stop reaction expansion: result=%+v reason=%q calls=%d", result, reason, api.reactionCalls)
	}
	post = &model.Post{ChannelId: "channel", RootId: "root", Message: "@reactions :)"}
	result, reason := p.MessageWillBeUpdated(nil, post, nil)
	if reason != "" || !strings.Contains(result.Message, "@alice") || !strings.Contains(result.Message, ":\u200b)") || api.reactionCalls != 1 {
		t.Fatalf("message filters not applied: result=%+v reason=%q calls=%d", result, reason, api.reactionCalls)
	}
}

func TestJoinLeaveMembershipHooks(t *testing.T) {
	p := &Plugin{configuration: &configuration{JoinLeaveFree_OnOffBool: true, JoinLeaveFree_BotUserId: "selector"}, joinLeaveFreeSelector: "selector"}
	member := &model.ChannelMember{UserId: "selector", ChannelId: "channel"}
	post := &model.Post{ChannelId: "channel", Type: "system_join_channel"}
	p.UserHasJoinedChannel(nil, member, nil)
	if _, reason := p.FilterPost(post); reason == "" {
		t.Fatal("joined channel was not filtered")
	}
	p.UserHasLeftChannel(nil, member, nil)
	if result, reason := p.FilterPost(post); result == nil || reason != "" {
		t.Fatal("left channel remained filtered")
	}
}

func TestJoinLeaveHooksConcurrentWithFiltering(t *testing.T) {
	p := &Plugin{configuration: &configuration{JoinLeaveFree_OnOffBool: true, JoinLeaveFree_BotUserId: "selector"}, joinLeaveFreeSelector: "selector"}
	member := &model.ChannelMember{UserId: "selector", ChannelId: "channel"}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				p.UserHasJoinedChannel(nil, member, nil)
				p.FilterPost(&model.Post{ChannelId: "channel", Type: "system_join_channel"})
				p.UserHasLeftChannel(nil, member, nil)
			}
		}()
	}
	wg.Wait()
}

type loadingChannelsAPI struct {
	plugin.API
	loading chan struct{}
	release chan struct{}
}

func (a *loadingChannelsAPI) LogDebug(string, ...any) {}

func (a *loadingChannelsAPI) GetTeamsForUser(string) ([]*model.Team, *model.AppError) {
	return []*model.Team{{Id: "team"}}, nil
}

func (a *loadingChannelsAPI) GetChannelsForTeamForUser(string, string, bool) ([]*model.Channel, *model.AppError) {
	close(a.loading)
	<-a.release
	return nil, nil
}

func TestJoinLeaveMembershipDuringReload(t *testing.T) {
	api := &loadingChannelsAPI{loading: make(chan struct{}), release: make(chan struct{})}
	p := &Plugin{configuration: &configuration{JoinLeaveFree_OnOffBool: true}}
	p.SetAPI(api)
	done := make(chan error, 1)
	go func() {
		done <- p.setupJoinLeaveFreeChannelIDs(&configuration{JoinLeaveFree_BotUserId: "selector"})
	}()
	<-api.loading
	hookDone := make(chan struct{})
	go func() {
		p.UserHasJoinedChannel(nil, &model.ChannelMember{UserId: "selector", ChannelId: "channel"}, nil)
		close(hookDone)
	}()
	close(api.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	<-hookDone
	if _, reason := p.FilterPost(&model.Post{ChannelId: "channel", Type: "system_join_channel"}); reason == "" {
		t.Fatal("membership event during reload was lost")
	}
}
