package main

import (
	"fmt"
	"regexp"
	"slices"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	ErrorChannelID          string
	AuditChannelID          string
	AuditLevel              string
	ConvertToTextEmojies    bool
	JoinLeaveFree_OnOffBool bool
	JoinLeaveFree_BotUserId string
	JoinLeaveFree_Cleanup   bool
	JoinLeaveFree_Admin     bool
	ModeratorBot_OnOffBool  bool
	ModeratorBot_Channels   []string
	Reactions_OnOffBool     bool
	ReactionChannelsEnabled bool
	ReactionChannels        []reactionChannelRule
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationUpdateLock sync.Mutex
	configurationLock       sync.RWMutex
	configuration           *configuration
	channelsLock            sync.RWMutex
	joinLeaveFreeChannelIDs map[string]bool
	joinLeaveFreeSelector   string
	pluginBot               model.Bot
	emojiRegexes            []*regexp.Regexp
	reporter                reporting.Reporter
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
	p.configurationUpdateLock.Lock()
	defer p.configurationUpdateLock.Unlock()
	config := &configuration{}
	if err := p.API.LoadPluginConfiguration(config); err != nil {
		return fmt.Errorf("load message utilities configuration: %w", err)
	}
	config.ModeratorBot_Channels = slices.Clone(config.ModeratorBot_Channels)
	if err := prepareReactionChannelRules(config); err != nil {
		return err
	}
	if config.JoinLeaveFree_OnOffBool {
		if err := p.setupJoinLeaveFreeChannelIDs(config); err != nil {
			return err
		}
	} else {
		p.channelsLock.Lock()
		p.joinLeaveFreeSelector = ""
		p.joinLeaveFreeChannelIDs = nil
		p.channelsLock.Unlock()
	}
	p.configurationLock.Lock()
	p.configuration = config
	p.configurationLock.Unlock()
	return nil
}

func (p *Plugin) OnActivate() error {
	p.configurationUpdateLock.Lock()
	defer p.configurationUpdateLock.Unlock()
	p.emojiRegexes = p.compileEmojiRegexes()
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-messages-bot", DisplayName: "f.kth.se-plugin",
		Description: "Moderates messages and reports message utility diagnostics.",
	})
	if err != nil {
		return err
	}
	p.pluginBot = *account
	_, err = bot.EnsureAllowExisting(p.API, model.Bot{
		Username: "reactions", DisplayName: "Tagga @reactions först i meddelandet.",
		Description: "Tagga alla som har reagerat på första meddelandet.",
	})
	if err != nil {
		return err
	}
	if config := p.getConfiguration(); config.JoinLeaveFree_OnOffBool {
		if err := p.setupJoinLeaveFreeChannelIDs(config); err != nil {
			return err
		}
	}
	return nil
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
	if config.JoinLeaveFree_OnOffBool {
		var reason string
		post, reason = p.filterJoinLeaveMessages(post, config)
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

func (p *Plugin) UserHasJoinedChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if config := p.getConfiguration(); member != nil && config.JoinLeaveFree_OnOffBool {
		if p.handleJoinLeaveFreeUserJoinedChannel(member) && (config.JoinLeaveFree_Cleanup || config.JoinLeaveFree_Admin) {
			go p.handleJoinLeaveFreeJoinActions(member.ChannelId, member.UserId)
		}
	}
}

func (p *Plugin) UserHasLeftChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if config := p.getConfiguration(); member != nil && config.JoinLeaveFree_OnOffBool {
		p.handleJoinLeaveFreeUserLeftChannel(member)
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
