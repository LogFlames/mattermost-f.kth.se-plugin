package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/onboarding"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	ErrorChannelID               string
	AuditChannelID               string
	AuditLevel                   string
	ConvertToTextEmojies         bool
	ModeratorBot_OnOffBool       bool
	ModeratorBot_Channels        []string
	Reactions_OnOffBool          bool
	ReactionChannelsEnabled      bool
	ReactionChannels             []reactionChannelRule
	ProfilePopoverWrapEnabled    bool
	AdminConsoleLayoutFixEnabled bool
	OnboardingEnabled            bool
	OnboardingAuthMethods        []string
	OnboardingDefaultTeams       []string
	TeamCommandsEnabled          bool
	TeamLeaveCleanupEnabled      bool
	MassAddEnabled               bool
	PostSearchEnabled            bool
	TownSquareSwitchEnabled      bool
	TeamRenameEnabled            bool
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationUpdateLock sync.Mutex
	configurationLock       sync.RWMutex
	adminActionLock         sync.Mutex
	configuration           *configuration
	pluginBot               model.Bot
	emojiRegexes            []*regexp.Regexp
	reporter                reporting.Reporter
	configState             dashboard.ConfigState
}

func (p *Plugin) getConfiguration() *configuration {
	p.configurationLock.RLock()
	defer p.configurationLock.RUnlock()
	if p.configuration == nil {
		return &configuration{}
	}
	return p.configuration
}

func (p *Plugin) OnConfigurationChange() error {
	return p.configState.Record(p.loadConfiguration())
}

func (p *Plugin) loadConfiguration() error {
	p.configurationUpdateLock.Lock()
	defer p.configurationUpdateLock.Unlock()
	config := &configuration{}
	if err := p.API.LoadPluginConfiguration(config); err != nil {
		return fmt.Errorf("load general configuration: %w", err)
	}
	config.ModeratorBot_Channels = slices.Clone(config.ModeratorBot_Channels)
	config.OnboardingAuthMethods = slices.Clone(config.OnboardingAuthMethods)
	config.OnboardingDefaultTeams = slices.Clone(config.OnboardingDefaultTeams)
	for _, method := range config.OnboardingAuthMethods {
		if _, ok := onboardingAuthServices[method]; !ok {
			return fmt.Errorf("invalid onboarding authentication method %q", method)
		}
	}
	if err := prepareReactionChannelRules(config); err != nil {
		return err
	}
	p.configurationLock.Lock()
	previous := p.configuration
	p.configuration = config
	p.configurationLock.Unlock()
	if previous != nil && (previous.ProfilePopoverWrapEnabled != config.ProfilePopoverWrapEnabled ||
		previous.AdminConsoleLayoutFixEnabled != config.AdminConsoleLayoutFixEnabled) {
		p.API.PublishWebSocketEvent("interface_fixes_changed", nil, &model.WebsocketBroadcast{})
	}
	return nil
}

func (p *Plugin) OnActivate() error {
	p.configurationUpdateLock.Lock()
	defer p.configurationUpdateLock.Unlock()
	p.emojiRegexes = p.compileEmojiRegexes()
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-general-bot", DisplayName: "f.kth.se-plugin",
		Description: "Reports general plugin actions and diagnostics.",
	})
	if err != nil {
		return err
	}
	p.pluginBot = *account
	_, err = bot.EnsureAllowExisting(p.API, model.Bot{
		Username: "moderator-bot", DisplayName: "Moderator",
		Description: "Reminds users in configured channels to add descriptive titles to top-level messages.",
	})
	if err != nil {
		return err
	}
	_, err = bot.EnsureAllowExisting(p.API, model.Bot{
		Username: "reactions", DisplayName: "Tagga @reactions först i meddelandet.",
		Description: "Tagga alla som har reagerat på första meddelandet",
	})
	if err != nil {
		return err
	}
	for _, command := range []*model.Command{
		p.massAddCommand(),
		{Trigger: "team", AutoComplete: true, AutoCompleteHint: "join|leave|list", AutoCompleteDesc: "Join, leave, or list teams"},
		{Trigger: "member", AutoComplete: true, AutoCompleteHint: "add|remove @USER [team]", AutoCompleteDesc: "Add or remove a member from a team (requires team member management permission)"},
	} {
		if err := p.API.RegisterCommand(command); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plugin) OnDeactivate() error {
	return nil
}

func (p *Plugin) ExecuteCommand(_ *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	fields := strings.Fields(args.Command)
	if len(fields) == 0 {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "Missing command."}, nil
	}
	config := p.getConfiguration()
	command := strings.TrimPrefix(fields[0], "/")
	enabled := true
	switch command {
	case "mass_add":
		enabled = config.MassAddEnabled
	case "team", "member":
		enabled = config.TeamCommandsEnabled
	}
	if !enabled {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "This general feature is disabled."}, nil
	}
	switch command {
	case "mass_add":
		return p.executeMassAddCommand(args)
	case "team":
		return p.teamCommand(args)
	case "member":
		return p.memberCommand(args)
	default:
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: fmt.Sprintf("Unknown command: %s", args.Command)}, nil
	}
}

func (p *Plugin) UserHasBeenCreated(_ *plugin.Context, user *model.User) {
	if user == nil || user.IsBot || user.DeleteAt != 0 || !p.getConfiguration().onboards(user.AuthService) {
		return
	}
	config := p.getConfiguration()
	teams, err := onboarding.GetTeams(p.API, slices.Clone(config.OnboardingDefaultTeams))
	if err == nil {
		err = onboarding.AddUserToTeams(p.API, user.Id, teams, func() bool {
			return p.getConfiguration().onboards(user.AuthService)
		})
	}
	if err != nil {
		p.reportError("Could not onboard user", "user_id", user.Id, "error", err)
	}
}

func (p *Plugin) FilterPost(post *model.Post) (*model.Post, string) {
	return p.filterPost(post, p.getConfiguration())
}

func (p *Plugin) filterPost(post *model.Post, config *configuration) (*model.Post, string) {
	if post.ChannelId == config.ErrorChannelID || post.ChannelId == config.AuditChannelID {
		return post, ""
	}
	if config.ConvertToTextEmojies {
		var reason string
		post, reason = p.InsertZeroWidthSpaces(post, config)
		if reason != "" {
			return post, reason
		}
	}
	if config.Reactions_OnOffBool {
		return p.filterReactions(post, config)
	}
	return post, ""
}

func (p *Plugin) MessageWillBePosted(context *plugin.Context, post *model.Post) (*model.Post, string) {
	return p.filterPost(post, p.getConfiguration())
}

func (p *Plugin) MessageWillBeUpdated(_ *plugin.Context, post, oldPost *model.Post) (*model.Post, string) {
	return p.filterPost(post, p.getConfiguration())
}

func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	if config := p.getConfiguration(); config.ModeratorBot_OnOffBool {
		p.moderatePostedMessage(post, config)
	}
}

func (p *Plugin) ReactionHasBeenAdded(_ *plugin.Context, reaction *model.Reaction) {
	if config := p.getConfiguration(); config.ReactionChannelsEnabled && reaction != nil {
		p.addReactorToChannels(reaction, config)
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
