package main

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/emoji"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/moderation/assets"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	ErrorChannelID          string
	AuditChannelID          string
	AuditLevel              string
	ThreadLockingEnabled    bool
	AtChannel_OnOffBool     bool
	MentionLimits_OnOffBool bool
	MentionLimits_Config    json.RawMessage

	limits mentionLimitsConfig
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationUpdateLock sync.Mutex
	configurationLock       sync.RWMutex
	configuration           *configuration
	pluginBot               model.Bot
	threadBot               model.Bot
	unfollowLock            sync.RWMutex
	unfollowBot             model.Bot
	unfollowWorker          *worker.Group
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
		return fmt.Errorf("load moderation configuration: %w", err)
	}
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
	p.configurationLock.Lock()
	if threadBot != nil {
		p.threadBot = *threadBot
	}
	p.configuration = config
	p.configurationLock.Unlock()
	if p.pluginBot.UserId != "" && p.unfollowWorker != nil && config.MentionLimits_OnOffBool && config.limits.anyAutoUnfollow() {
		if err := p.setupUnfollowBot(); err != nil {
			p.reportError("Could not set up automatic unfollow; new threads requiring protection will be rejected", "error", err)
		}
	}
	return nil
}

func (p *Plugin) OnActivate() error {
	p.configurationUpdateLock.Lock()
	defer p.configurationUpdateLock.Unlock()
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-moderation-bot", DisplayName: "f.kth.se-plugin",
		Description: "Moderates channel-wide mentions and reports moderation diagnostics.",
	})
	if err != nil {
		return err
	}
	p.pluginBot = *account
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
		Trigger: "thread", AutoComplete: true, AutoCompleteHint: "lock|lock-but-allow-channel|unlock [post-id]",
		AutoCompleteDesc: "Lock or unlock a thread (system admins only)",
	}); err != nil {
		return fmt.Errorf("register thread command: %w", err)
	}
	if err := p.startUnfollowWorker(); err != nil {
		p.reportError("Could not start automatic unfollow worker", "error", err)
	} else if config := p.getConfiguration(); config.MentionLimits_OnOffBool && config.limits.anyAutoUnfollow() {
		if err := p.setupUnfollowBot(); err != nil {
			p.reportError("Could not set up automatic unfollow; new threads requiring protection will be rejected", "error", err)
		}
	}
	return nil
}

func (p *Plugin) OnDeactivate() error {
	if p.unfollowWorker != nil {
		p.unfollowWorker.Stop()
	}
	return nil
}

func (p *Plugin) MessageWillBePosted(context *plugin.Context, post *model.Post) (*model.Post, string) {
	config := p.getConfiguration()
	if post != nil {
		post.DelProp(unfollowPostProp)
		if post.RootId != "" && config.ThreadLockingEnabled {
			if reason := p.checkThreadLocked(post); reason != "" {
				return nil, reason
			}
		}
		if post.ChannelId == config.ErrorChannelID || post.ChannelId == config.AuditChannelID {
			return post, ""
		}
	}
	if reason, rejected := p.rejectThresholdMention(post, config, context, false); rejected {
		return post, reason
	}
	return post, ""
}

func (p *Plugin) MessageWillBeUpdated(context *plugin.Context, post, oldPost *model.Post) (*model.Post, string) {
	config := p.getConfiguration()
	if post != nil && oldPost != nil {
		post.DelProp(unfollowPostProp)
		if marker := oldPost.GetProp(unfollowPostProp); marker != nil {
			post.AddProp(unfollowPostProp, marker)
		}
	}
	if post != nil && (post.ChannelId == config.ErrorChannelID || post.ChannelId == config.AuditChannelID) {
		return post, ""
	}
	if reason, rejected := p.rejectThresholdMention(post, config, context, true); rejected {
		return post, reason
	}
	return post, ""
}

func (p *Plugin) ScheduledPostWillBeCreated(context *plugin.Context, scheduled *model.ScheduledPost) (*model.ScheduledPost, string) {
	if scheduled == nil {
		return nil, "The scheduled post is unavailable."
	}
	post, err := scheduled.ToPost()
	if err != nil {
		p.reportError("Could not check scheduled post for mention rules", "scheduled_post_id", scheduled.Id, "channel_id", scheduled.ChannelId, "error", err)
		return nil, unverifiedReason
	}
	config := p.getConfiguration()
	decision := p.evaluateThresholdMentions(post, config)
	if decision.Action == mentionReject {
		return nil, decision.Reason
	}
	if decision.Action == mentionLock && post.RootId != "" {
		if !config.ThreadLockingEnabled || p.getThreadBotID() == "" {
			return nil, "Your scheduled message was not created: thread notification protection is unavailable. Ask a system administrator to enable and configure thread locking."
		}
		if p.sendMentionReviewIfAvailable(post, decision, config, context, true) {
			return nil, "Your scheduled message was not created. Use the thread notice to lock it, then schedule it again."
		}
		return nil, "Your scheduled message was not created: this thread must be locked to allow channel-wide mentions. Ask a system administrator to run `/thread lock-but-allow-channel` in the thread, then schedule the message again."
	}
	return scheduled, ""
}

func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	p.recordUnfollowRoot(post)
	p.notifyChannelMentionReplyProtection(post)
}

func main() {
	plugin.ClientMain(&Plugin{})
}

func (p *Plugin) ensureThreadEmoji() error {
	return emoji.Require(p.API, threadLockedEmoji)
}

func (p *Plugin) ensureThreadBot() (*model.Bot, error) {
	account, err := bot.EnsureAllowExisting(p.API, model.Bot{
		Username: "f.kth.se-thread-locked-bot", DisplayName: "Thread Locked",
		Description: "Marks locked threads and notifies users when replies are prevented.",
	})
	if err != nil {
		return nil, err
	}
	if account.OwnerId == p.API.GetPluginID() {
		if appErr := p.API.SetProfileImage(account.UserId, assets.ThreadLockedImage); appErr != nil {
			return nil, fmt.Errorf("set thread-locked bot profile image: %w", appErr)
		}
	}
	return account, nil
}
