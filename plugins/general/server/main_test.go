package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type messageTestAPI struct {
	plugin.API
	reactionCalls  int
	reactionErr    *model.AppError
	reactions      []*model.Reaction
	userErr        *model.AppError
	failedUserID   string
	missingUser    bool
	botUser        bool
	ephemeralCalls int
	errors         []string
	posts          []*model.Post
}

type messageBotTestAPI struct {
	plugin.API
	bots        map[string]*model.Bot
	profileID   string
	profileData []byte
	profileErr  *model.AppError
}

func (a *messageBotTestAPI) GetPluginID() string                  { return "general" }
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
		{name: "user owned reactions", serviceOwner: "general", reactionOwner: "user"},
		{name: "other plugin reactions", serviceOwner: "general", reactionOwner: "old-plugin"},
		{name: "foreign service bot rejected", serviceOwner: "user", reactionOwner: "user", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &messageBotTestAPI{bots: map[string]*model.Bot{
				"f.kth.se-general-bot": {UserId: "f.kth.se-general-bot", OwnerId: tc.serviceOwner},
				"reactions":            {UserId: "reactions", OwnerId: tc.reactionOwner, DisplayName: "unchanged"},
			}}
			p := &Plugin{}
			p.SetAPI(api)
			err := p.OnActivate()
			if err == nil {
				defer p.OnDeactivate()
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("activate: %v", err)
			}
			if api.bots["reactions"].OwnerId != tc.reactionOwner || api.bots["reactions"].DisplayName != "unchanged" {
				t.Fatal("foreign reactions bot was modified")
			}
			if err == nil {
				moderatorBot := api.bots["moderator-bot"]
				if moderatorBot == nil || moderatorBot.Description != "Reminds users in configured channels to add descriptive titles to top-level messages." {
					t.Fatalf("moderator bot was not created with its description: %+v", moderatorBot)
				}
			}
			if api.bots["f.kth.se-thread-locked-bot"] != nil || api.profileID != "" {
				t.Fatal("message utilities initialized moderation bots")
			}
		})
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
	return &model.User{Username: "alice", IsBot: a.botUser}, nil
}
func (a *messageTestAPI) SendEphemeralPost(string, *model.Post) *model.Post {
	a.ephemeralCalls++
	return &model.Post{}
}
func (a *messageTestAPI) LogDebug(string, ...any) {}
func (a *messageTestAPI) LogError(message string, fields ...any) {
	a.errors = append(a.errors, fmt.Sprint(message, fields))
}
func (a *messageTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.posts = append(a.posts, post)
	return post, nil
}

func TestModeratorIgnoresBotMessages(t *testing.T) {
	api := &messageTestAPI{botUser: true}
	p := &Plugin{
		configuration: &configuration{ModeratorBot_Channels: []string{"channel"}},
		pluginBot:     model.Bot{UserId: "moderator-bot"},
	}
	p.SetAPI(api)

	p.moderatePostedMessage(&model.Post{
		Id:        "post",
		UserId:    "another-bot",
		ChannelId: "channel",
		Message:   "A message without a title",
	}, p.getConfiguration())

	if api.ephemeralCalls != 0 {
		t.Fatalf("moderator sent %d reminders to a bot", api.ephemeralCalls)
	}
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
		ConvertToTextEmojies: true, Reactions_OnOffBool: true,
	}}
	p.SetAPI(api)
	p.emojiRegexes = p.compileEmojiRegexes()
	post := &model.Post{ChannelId: "channel", RootId: "root", Message: "@reactions :)"}
	result, reason := p.MessageWillBeUpdated(nil, post, nil)
	if reason != "" || !strings.Contains(result.Message, "@alice") || !strings.Contains(result.Message, ":\u200b)") || api.reactionCalls != 1 {
		t.Fatalf("message filters not applied: result=%+v reason=%q calls=%d", result, reason, api.reactionCalls)
	}
}
