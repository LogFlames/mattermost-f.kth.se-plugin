package main

import (
	"fmt"
	"regexp"
	"slices"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/emoji"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/message-utilities/assets"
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
	ModeratorBot_OnOffBool  bool
	ModeratorBot_Channels   []string
	Reactions_OnOffBool     bool
	ThreadBlockingEnabled   bool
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
	threadBot               model.Bot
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

func (p *Plugin) getThreadBotID() string {
	p.configurationLock.RLock()
	defer p.configurationLock.RUnlock()
	return p.threadBot.UserId
}

func (p *Plugin) OnConfigurationChange() error {
	p.configurationUpdateLock.Lock()
	defer p.configurationUpdateLock.Unlock()
	config := &configuration{}
	if err := p.API.LoadPluginConfiguration(config); err != nil {
		return fmt.Errorf("load message utilities configuration: %w", err)
	}
	config.ModeratorBot_Channels = slices.Clone(config.ModeratorBot_Channels)
	var threadBot *model.Bot
	if config.ThreadBlockingEnabled && p.pluginBot.UserId != "" {
		if err := p.ensureThreadEmoji(); err != nil {
			p.reportError("Could not verify thread-blocked emoji; check it exists in Mattermost", "error", err)
			return err
		}
		if !p.getConfiguration().ThreadBlockingEnabled || p.getThreadBotID() == "" {
			var err error
			threadBot, err = p.ensureThreadBot()
			if err != nil {
				p.reportError("Could not set up thread-blocked bot", "error", err)
				return err
			}
		}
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
	if threadBot != nil {
		p.threadBot = *threadBot
	}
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
	if p.getConfiguration().ThreadBlockingEnabled {
		if err := p.ensureThreadEmoji(); err != nil {
			p.reportError("Could not verify thread-blocked emoji; check it exists in Mattermost", "error", err)
			return err
		}
		threadBot, err := p.ensureThreadBot()
		if err != nil {
			p.reportError("Could not set up thread-blocked bot", "error", err)
			return err
		}
		p.configurationLock.Lock()
		p.threadBot = *threadBot
		p.configurationLock.Unlock()
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger: "thread", AutoComplete: true, AutoCompleteHint: "block|unblock [post-id]",
		AutoCompleteDesc: "Block or unblock a thread (system admins only)",
	}); err != nil {
		return fmt.Errorf("register thread command: %w", err)
	}
	if config := p.getConfiguration(); config.JoinLeaveFree_OnOffBool {
		return p.setupJoinLeaveFreeChannelIDs(config)
	}
	return nil
}

func (p *Plugin) FilterPost(post *model.Post) (*model.Post, string) {
	config := p.getConfiguration()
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

func (p *Plugin) MessageWillBePosted(_ *plugin.Context, post *model.Post) (*model.Post, string) {
	if post != nil && post.RootId != "" && p.getConfiguration().ThreadBlockingEnabled {
		if reason := p.checkThreadBlocked(post); reason != "" {
			return nil, reason
		}
	}
	return p.FilterPost(post)
}

func (p *Plugin) MessageWillBeUpdated(_ *plugin.Context, post, _ *model.Post) (*model.Post, string) {
	return p.FilterPost(post)
}

func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	if config := p.getConfiguration(); config.ModeratorBot_OnOffBool {
		p.moderatePostedMessage(post, config)
	}
}

func (p *Plugin) UserHasJoinedChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if config := p.getConfiguration(); member != nil && config.JoinLeaveFree_OnOffBool {
		p.handleJoinLeaveFreeUserJoinedChannel(member)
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

func (p *Plugin) ensureThreadEmoji() error {
	return emoji.Require(p.API, threadBlockedEmoji)
}

func (p *Plugin) ensureThreadBot() (*model.Bot, error) {
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-thread-blocked-bot", DisplayName: "Thread Blocked",
		Description: "Marks blocked threads and notifies users when replies are blocked.",
	})
	if err != nil {
		return nil, err
	}
	if appErr := p.API.SetProfileImage(account.UserId, assets.ThreadBlockedImage); appErr != nil {
		return nil, fmt.Errorf("set thread-blocked bot profile image: %w", appErr)
	}
	return account, nil
}
