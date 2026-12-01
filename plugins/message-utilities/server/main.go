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
	Enabled                 bool
	ErrorChannelID          string
	AuditChannelID          string
	ConvertToTextEmojies    bool
	DebugLogging            bool
	LoggingChannelID        string
	JoinLeaveFree_OnOffBool bool
	JoinLeaveFree_BotUserId string
	ModeratorBot_OnOffBool  bool
	ModeratorBot_Channels   []string
	Reactions_OnOffBool     bool
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationUpdateLock     sync.Mutex
	configurationLock           sync.RWMutex
	configuration               *configuration
	channelsLock                sync.RWMutex
	join_leave_free_channel_ids map[string]bool
	joinLeaveFreeSelector       string
	pluginBot                   model.Bot
	emoji_regexes               []*regexp.Regexp
	reporter                    reporting.Reporter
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
	if config.Enabled && config.JoinLeaveFree_OnOffBool {
		if err := p.JoinLeaveFree_SetupChannelIds(config); err != nil {
			return err
		}
	} else {
		p.channelsLock.Lock()
		p.joinLeaveFreeSelector = ""
		p.join_leave_free_channel_ids = nil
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
	p.emoji_regexes = p.compileEmojiRegexes()
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-messages-bot", DisplayName: "Message utilities",
		Description: "Moderates messages and reports message utility diagnostics.",
	})
	if err != nil {
		return err
	}
	p.pluginBot = *account
	_, err = bot.Ensure(p.API, model.Bot{
		Username: "reactions", DisplayName: "Tagga @reactions först i meddelandet.",
		Description: "Tagga alla som har reagerat på första meddelandet.",
	})
	if err != nil {
		return err
	}
	if config := p.getConfiguration(); config.Enabled && config.JoinLeaveFree_OnOffBool {
		return p.JoinLeaveFree_SetupChannelIds(config)
	}
	return nil
}

func (p *Plugin) FilterPost(post *model.Post) (*model.Post, string) {
	config := p.getConfiguration()
	if !config.Enabled {
		return post, ""
	}
	if post.ChannelId == config.LoggingChannelID || post.ChannelId == config.ErrorChannelID || post.ChannelId == config.AuditChannelID {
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
		post, reason = p.JoinLeaveFree_Filter(post, config)
		if reason != "" {
			return post, reason
		}
	}
	if config.Reactions_OnOffBool {
		return p.Reactions_Filter(post, config)
	}
	return post, ""
}

func (p *Plugin) MessageWillBePosted(_ *plugin.Context, post *model.Post) (*model.Post, string) {
	return p.FilterPost(post)
}

func (p *Plugin) MessageWillBeUpdated(_ *plugin.Context, post, _ *model.Post) (*model.Post, string) {
	return p.FilterPost(post)
}

func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	if config := p.getConfiguration(); config.Enabled && config.ModeratorBot_OnOffBool {
		p.Moderator_MessageHasBeenPosted(post, config)
	}
}

func (p *Plugin) UserHasJoinedChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if config := p.getConfiguration(); member != nil && config.Enabled && config.JoinLeaveFree_OnOffBool {
		p.JoinLeaveFree_UserJoinedChannel(member)
	}
}

func (p *Plugin) UserHasLeftChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if config := p.getConfiguration(); member != nil && config.Enabled && config.JoinLeaveFree_OnOffBool {
		p.JoinLeaveFree_UserLeftChannel(member)
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
