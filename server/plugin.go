package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi"
)

// Plugin implements the interface expected by the Mattermost server to communicate between the server and plugin processes.
type Plugin struct {
	plugin.MattermostPlugin

	configurationLock sync.RWMutex
	configuration     *configuration

	// Global
	pluginBot     model.Bot
	translatorBot model.Bot

	categoryCancel          context.CancelFunc
	categoryDone            chan struct{}
	googleSyncWake          chan struct{}
	googleUsergroupSyncWake chan struct{}

	statsLock  sync.Mutex
	statsStore *pluginapi.Client

	// Join-Leave-Free
	join_leave_free_channel_ids map[string]bool

	// Moderator
	moderator_channels map[string]bool

	// Reactions
	reactionsBotUserId string

	// emoji regexes
	emoji_regexes []*regexp.Regexp
}

// See https://developers.mattermost.com/extend/plugins/server/reference/
func (p *Plugin) FilterPost(post *model.Post) (*model.Post, string) {
	configuration := p.getConfiguration()

	if post.ChannelId == configuration.LoggingChannelID {
		return post, ""
	}

	if configuration.ConvertToTextEmojies {
		post, rejectReason := p.InsertZeroWidthSpaces(post, configuration)
		if rejectReason != "" {
			return post, rejectReason
		}
	}

	if configuration.JoinLeaveFree_OnOffBool {
		post, rejectReason := p.JoinLeaveFree_Filter(post, configuration)
		if rejectReason != "" {
			return post, rejectReason
		}
	}

	if configuration.Reactions_OnOffBool {
		post, rejectReason := p.Reactions_Filter(post, configuration)
		if rejectReason != "" {
			return post, rejectReason
		}
	}

	return post, ""
}

func (p *Plugin) MessageWillBePosted(_ *plugin.Context, post *model.Post) (*model.Post, string) {
	return p.FilterPost(post)
}

func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	if p.configuration.ModeratorBot_OnOffBool {
		p.Moderator_MessageHasBeenPosted(post, p.getConfiguration())
	}
	if p.configuration.TranslatorBot_OnOffBool {
		p.translatorMessageHasBeenPosted(post)
	}
}

func (p *Plugin) ReactionHasBeenAdded(_ *plugin.Context, reaction *model.Reaction) {
	if p.configuration.TranslatorBot_OnOffBool {
		p.translatorReactionHasBeenAdded(reaction)
	}
}

func (p *Plugin) MessageWillBeUpdated(_ *plugin.Context, newPost *model.Post, _ *model.Post) (*model.Post, string) {
	return p.FilterPost(newPost)
}

func (p *Plugin) UserHasJoinedChannel(_ *plugin.Context, channelMember *model.ChannelMember, actor *model.User) {
	configuration := p.getConfiguration()

	if configuration.InternationalStudents_OnOffBool {
		p.InternationalStudents_UserJoinedChannel(channelMember, configuration)
	}

	if configuration.JoinLeaveFree_OnOffBool {
		p.JoinLeaveFree_UserJoinedChannel(channelMember, configuration)
	}
}

func (p *Plugin) UserHasBeenCreated(_ *plugin.Context, user *model.User) {
	if user == nil {
		return
	}

	if p.getConfiguration().InternationalStudents_OnOffBool {
		if err := p.InternationalStudents_UserCreated(user); err != nil {
			p.API.LogError("International student setup failed", "user_id", user.Id, "error", err.Error())
		}
	}
	if p.getConfiguration().OIDCOnboarding_OnOffBool {
		if err := p.OIDCOnboarding_UserCreated(user); err != nil {
			p.API.LogError("OIDC onboarding failed", "user_id", user.Id, "error", err.Error())
		}
	}
}

func (p *Plugin) UserHasLeftChannel(_ *plugin.Context, channelMember *model.ChannelMember, actor *model.User) {
	if channelMember == nil {
		return
	}
	p.queueLeftChannelCategory(channelMember)
	configuration := p.getConfiguration()

	if configuration.JoinLeaveFree_OnOffBool {
		p.JoinLeaveFree_UserLeftChannel(channelMember, configuration)
	}
}

func (p *Plugin) ExecuteCommand(c *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	trigger := strings.TrimPrefix(strings.Fields(args.Command)[0], "/")
	switch trigger {
	case "mass_add":
		if res, err := p.MassAdd_ExecuteCommand(c, args); err != nil {
			return nil, err
		} else {
			return res, nil
		}
	case "force_sync_categories":
		return p.forceSyncCategories(args)
	case "force_sync_internationals":
		return p.forceSyncInternationals(args)
	case "default_channel":
		return p.defaultChannelCommand(args)
	case "google":
		if len(strings.Fields(args.Command)) > 3 {
			_ = p.API.SendEphemeralPost(args.UserId, &model.Post{
				UserId:    p.pluginBot.UserId,
				ChannelId: args.ChannelId,
				Message:   fmt.Sprintf("You just sent:\n```text\n%s\n```", args.Command),
				Type:      model.PostTypeEphemeral,
			})
		}
		return p.googleGroupCommand(args)
	case "ggroup":
		expanded := *args
		if len(strings.Fields(args.Command)) > 2 {
			_ = p.API.SendEphemeralPost(args.UserId, &model.Post{
				UserId:    p.pluginBot.UserId,
				ChannelId: args.ChannelId,
				Message:   fmt.Sprintf("You just sent:\n```text\n%s\n```", args.Command),
				Type:      model.PostTypeEphemeral,
			})
		}
		expanded.Command = "/google group " + strings.Join(strings.Fields(args.Command)[1:], " ")
		response, err := p.googleGroupCommand(&expanded)
		if response != nil && strings.HasPrefix(response.Text, "Usage: `/google group") {
			response.Text = strings.Replace(response.Text, "/google group", "/ggroup", 1)
		}
		return response, err
	case "keycloak":
		return p.keycloakCommand(args)
	case "team":
		return p.teamCommand(args)
	case "member":
		return p.memberCommand(args)
	default:
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         fmt.Sprintf("Unknown command: %s", args.Command),
		}, nil
	}
}

func (p *Plugin) OnActivate() error {
	configuration := p.getConfiguration()

	p.emoji_regexes = p.compileEmojiRegexes()

	if err := p.EnsureBot(); err != nil {
		return err
	}

	if err := p.EnsureReactionsBot(); err != nil {
		return err
	}
	if err := p.EnsureTranslatorBot(); err != nil {
		return err
	}

	if configuration.JoinLeaveFree_OnOffBool {
		if err := p.JoinLeaveFree_SetupChannelIds(); err != nil {
			return err
		}
	}

	command := p.MassAdd_GetCommand()
	if err := p.API.RegisterCommand(command); err != nil {
		return err
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger:          "force_sync_categories",
		AutoComplete:     true,
		AutoCompleteDesc: "Sync default categories for all public and private channels in this team (team admins only)",
	}); err != nil {
		return err
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger:          "force_sync_internationals",
		AutoComplete:     true,
		AutoCompleteDesc: "Re-add international students in this team to configured international channels (team admins only)",
	}); err != nil {
		return err
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger:          "default_channel",
		AutoComplete:     true,
		AutoCompleteHint: "set|unset|list",
		AutoCompleteDesc: "Manage this team's default channels (team admins only)",
	}); err != nil {
		return err
	}
	const google_group_autocompldesc string = "Add/remove Google Groups to channels and teams"
	if err := p.API.RegisterCommand(&model.Command{
		Trigger:          "google",
		AutoComplete:     true,
		AutoCompleteHint: "group add|remove|team|sync|manage ...",
		AutoCompleteDesc: google_group_autocompldesc,
	}); err != nil {
		return err
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger:          "ggroup",
		AutoComplete:     true,
		AutoCompleteHint: "add|remove|team|sync|manage ...",
		AutoCompleteDesc: google_group_autocompldesc + " (alias)",
	}); err != nil {
		return err
	}
	if err := p.registerKeycloakCommand(); err != nil {
		return err
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger:          "team",
		AutoComplete:     true,
		AutoCompleteHint: "join|leave|list",
		AutoCompleteDesc: "Join, leave, or list teams",
	}); err != nil {
		return err
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger:          "member",
		AutoComplete:     true,
		AutoCompleteHint: "add|remove @<user> [team]",
		AutoCompleteDesc: "Add or remove a member from a team (team admins only)",
	}); err != nil {
		return err
	}

	return p.startCategoryWorker()
}
