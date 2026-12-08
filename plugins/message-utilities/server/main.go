package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sync"
	"time"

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
	ThreadLockingEnabled    bool

	AtChannel_OnOffBool        bool
	MentionLimits_OnOffBool    bool
	MentionLimits_Config       json.RawMessage
	MentionOverrides_OnOffBool bool
	MentionOverrides_Config    json.RawMessage

	limits    mentionLimitsConfig
	overrides []mentionOverrideEntry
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
	defaultChannels         defaultChannelCache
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
	if err := config.parseMentions(); err != nil {
		p.reportError("Invalid mention rule configuration; keeping the previous settings", "error", err)
		return err
	}
	var threadBot *model.Bot
	if config.ThreadLockingEnabled && p.pluginBot.UserId != "" {
		if err := p.ensureThreadEmoji(); err != nil {
			p.reportError("Could not verify thread-locked emoji; check it exists in Mattermost", "error", err)
			return err
		}
		if !p.getConfiguration().ThreadLockingEnabled || p.getThreadBotID() == "" {
			var err error
			threadBot, err = p.ensureThreadBot()
			if err != nil {
				p.reportError("Could not set up thread-locked bot", "error", err)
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
	p.defaultChannels.mu.Lock()
	p.defaultChannels.expires = time.Time{}
	p.defaultChannels.mu.Unlock()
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
	if p.getConfiguration().ThreadLockingEnabled {
		if err := p.ensureThreadEmoji(); err != nil {
			p.reportError("Could not verify thread-locked emoji; check it exists in Mattermost", "error", err)
			return err
		}
		threadBot, err := p.ensureThreadBot()
		if err != nil {
			p.reportError("Could not set up thread-locked bot", "error", err)
			return err
		}
		p.configurationLock.Lock()
		p.threadBot = *threadBot
		p.configurationLock.Unlock()
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger: "at-channel", AutoComplete: true, AutoCompleteHint: "<text>",
		AutoCompleteDesc: "In a thread, post text and a link to the thread in the channel",
	}); err != nil {
		return fmt.Errorf("register at-channel command: %w", err)
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger: "thread", AutoComplete: true, AutoCompleteHint: "lock|unlock [post-id]",
		AutoCompleteDesc: "Lock or unlock a thread (system admins only)",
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
	if reason, rejected := p.rejectMention(post, config); rejected {
		return post, reason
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
	if post != nil && post.RootId != "" && p.getConfiguration().ThreadLockingEnabled {
		if reason := p.checkThreadLocked(post); reason != "" {
			return nil, reason
		}
	}
	return p.FilterPost(post)
}

func (p *Plugin) MessageWillBeUpdated(_ *plugin.Context, post, _ *model.Post) (*model.Post, string) {
	return p.FilterPost(post)
}

func (p *Plugin) MessageHasBeenUpdated(_ *plugin.Context, post, _ *model.Post) {
	p.lockMentionThread(post, p.getConfiguration())
}

func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	p.lockMentionThread(post, p.getConfiguration())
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
	return emoji.Require(p.API, threadLockedEmoji)
}

func (p *Plugin) ensureThreadBot() (*model.Bot, error) {
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-thread-locked-bot", DisplayName: "Thread Locked",
		Description: "Marks locked threads and notifies users when replies are prevented.",
	})
	if err != nil {
		return nil, err
	}
	if appErr := p.API.SetProfileImage(account.UserId, assets.ThreadLockedImage); appErr != nil {
		return nil, fmt.Errorf("set thread-locked bot profile image: %w", appErr)
	}
	return account, nil
}
