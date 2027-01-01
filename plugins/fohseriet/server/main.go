package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/emoji"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const statusInterval = 30 * time.Second

type configuration struct {
	ErrorChannelID        string
	AuditChannelID        string
	AuditLevel            string
	Fohsare               []string
	Teams                 []string
	EmojiRules            []emojiRule
	EmojiEnabled          bool
	AllTeams              bool
	IncludeDirectMessages bool
	StatusEnabled         bool
}

type emojiRule struct {
	Emojis      []string `json:"emojis"`
	Replacement string   `json:"replacement"`
}

type Plugin struct {
	plugin.MattermostPlugin
	mu       sync.RWMutex
	config   configuration
	botID    string
	workers  *worker.Group
	wake     chan struct{}
	reporter reporting.Reporter
	// configState records the latest configuration load for the dashboard status page.
	configState dashboard.ConfigState
}

func (p *Plugin) OnConfigurationChange() error {
	return p.configState.Record(p.loadConfiguration())
}

func (p *Plugin) loadConfiguration() error {
	var config configuration
	if err := p.API.LoadPluginConfiguration(&config); err != nil {
		return fmt.Errorf("load Föhseriet configuration: %w", err)
	}
	config.Fohsare = slices.Clone(config.Fohsare)
	config.Teams = slices.Clone(config.Teams)
	config.EmojiRules = slices.Clone(config.EmojiRules)
	if config.EmojiEnabled {
		seen := make(map[string]bool)
		replacements := make([]string, len(config.EmojiRules))
		for i := range config.EmojiRules {
			rule := &config.EmojiRules[i]
			rule.Emojis = slices.Clone(rule.Emojis)
			if len(rule.Emojis) == 0 {
				return fmt.Errorf("emoji rule %d requires at least one protected emoji", i+1)
			}
			replacement, err := emoji.ParseName(rule.Replacement)
			if err != nil {
				return fmt.Errorf("emoji rule %d replacement: %w", i+1, err)
			}
			replacements[i] = replacement
			for j, value := range rule.Emojis {
				name, err := emoji.ParseName(value)
				if err != nil {
					return fmt.Errorf("emoji rule %d: %w", i+1, err)
				}
				if seen[name] {
					return fmt.Errorf("emoji rule %d repeats a protected emoji", i+1)
				}
				if value == rule.Replacement {
					return fmt.Errorf("emoji rule %d cannot replace an emoji with itself", i+1)
				}
				seen[name] = true
				rule.Emojis[j] = name
			}
		}
		for i, replacement := range replacements {
			if seen[replacement] {
				return fmt.Errorf("emoji rule %d cannot use a protected emoji as its replacement", i+1)
			}
		}
	}
	p.mu.Lock()
	p.config = config
	wake := p.wake
	p.mu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	return nil
}

func (p *Plugin) snapshot() (configuration, string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.config, p.botID
}

func (p *Plugin) OnActivate() error {
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-fohseriet-bot", DisplayName: "Föhseriet",
		Description: "Reports Föhseriet plugin operations.",
	})
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.botID = account.UserId
	p.wake = make(chan struct{}, 1)
	wake := p.wake
	p.mu.Unlock()
	p.workers = worker.Start(context.Background(), func(ctx context.Context) {
		p.runStatusWorker(ctx, wake, statusInterval)
	})
	return nil
}

func (p *Plugin) runStatusWorker(ctx context.Context, wake <-chan struct{}, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	p.refreshStatuses(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			p.refreshStatuses(ctx)
		case <-ticker.C:
			p.refreshStatuses(ctx)
		}
	}
}

func (p *Plugin) OnDeactivate() error {
	if p.workers != nil {
		p.workers.Stop()
	}
	p.mu.Lock()
	p.wake = nil
	p.botID = ""
	p.mu.Unlock()
	return nil
}

func (p *Plugin) refreshStatuses(ctx context.Context) {
	config, _ := p.snapshot()
	if !config.StatusEnabled {
		return
	}
	for _, userID := range config.Fohsare {
		if ctx.Err() != nil {
			return
		}
		p.mu.RLock()
		if !p.config.StatusEnabled || !slices.Contains(p.config.Fohsare, userID) {
			p.mu.RUnlock()
			continue
		}
		errorChannel, botID := p.config.ErrorChannelID, p.botID
		p.mu.RUnlock()
		status, appErr := p.API.UpdateUserStatus(userID, model.StatusOnline)
		if appErr != nil {
			p.reporter.Error(p.API, botID, errorChannel, "Could not refresh Föhseriet user status", "user_id", userID, "error", appErr)
		} else if status == nil || status.Status != model.StatusOnline {
			p.reporter.Error(p.API, botID, errorChannel, "Could not refresh Föhseriet user status", "user_id", userID, "error", fmt.Errorf("status update did not return online"))
		}
	}
}

func (p *Plugin) channelInScope(channelID string, config configuration, botID string) (bool, error) {
	channel, appErr := p.API.GetChannel(channelID)
	if appErr != nil {
		p.reporter.Error(p.API, botID, config.ErrorChannelID, "Could not determine Föhseriet emoji team", "channel_id", channelID, "error", appErr)
		return false, appErr
	}
	if channel == nil {
		err := fmt.Errorf("channel lookup returned no channel")
		p.reporter.Error(p.API, botID, config.ErrorChannelID, "Could not determine Föhseriet emoji team", "channel_id", channelID, "error", err)
		return false, err
	}
	if channel.Type == model.ChannelTypeDirect || channel.Type == model.ChannelTypeGroup {
		return config.IncludeDirectMessages, nil
	}
	return channel.TeamId != "" && (config.AllTeams || slices.Contains(config.Teams, channel.TeamId)), nil
}

func (p *Plugin) audit(config configuration, botID, message, userID, channelID, postID string) {
	text := fmt.Sprintf("%s User: `%s`; channel: `%s`; post: `%s`.", message, userID, channelID, postID)
	if err := reporting.AuditAll(p.API, botID, config.AuditLevel, config.AuditChannelID, text); err != nil {
		p.reporter.Error(p.API, botID, config.ErrorChannelID, "Could not report Föhseriet emoji enforcement", "user_id", userID, "channel_id", channelID, "post_id", postID, "error", err)
	}
}

func (p *Plugin) filterPost(post *model.Post) (*model.Post, string) {
	if post == nil {
		return nil, ""
	}
	config, botID := p.snapshot()
	if !config.EmojiEnabled || slices.Contains(config.Fohsare, post.UserId) {
		return post, ""
	}
	var pairs []string
	for _, rule := range config.EmojiRules {
		for _, name := range rule.Emojis {
			pairs = append(pairs, ":"+name+":", rule.Replacement)
		}
	}
	message := strings.NewReplacer(pairs...).Replace(post.Message)
	if message == post.Message {
		return post, ""
	}
	inScope, err := p.channelInScope(post.ChannelId, config, botID)
	if err != nil {
		return nil, "Unable to verify emoji permissions; please try again."
	}
	if !inScope {
		return post, ""
	}
	result := post.Clone()
	result.Message = message
	p.audit(config, botID, "Emoji replacement requested before the post was committed.", post.UserId, post.ChannelId, post.Id)
	return result, ""
}

func (p *Plugin) MessageWillBePosted(_ *plugin.Context, post *model.Post) (*model.Post, string) {
	return p.filterPost(post)
}

func (p *Plugin) MessageWillBeUpdated(_ *plugin.Context, post, oldPost *model.Post) (*model.Post, string) {
	if post == nil {
		return nil, ""
	}
	if oldPost != nil && post.Message == oldPost.Message {
		return post, ""
	}
	return p.filterPost(post)
}

func (p *Plugin) ReactionHasBeenAdded(_ *plugin.Context, reaction *model.Reaction) {
	if reaction == nil {
		return
	}
	config, botID := p.snapshot()
	if !config.EmojiEnabled || slices.Contains(config.Fohsare, reaction.UserId) {
		return
	}
	protected := false
	for _, rule := range config.EmojiRules {
		if slices.Contains(rule.Emojis, reaction.EmojiName) {
			protected = true
			break
		}
	}
	if !protected {
		return
	}
	post, appErr := p.API.GetPost(reaction.PostId)
	if appErr != nil {
		p.reporter.Error(p.API, botID, config.ErrorChannelID, "Could not determine Föhseriet reaction post", "post_id", reaction.PostId, "user_id", reaction.UserId, "error", appErr)
		return
	}
	if post == nil {
		p.reporter.Error(p.API, botID, config.ErrorChannelID, "Could not determine Föhseriet reaction post", "post_id", reaction.PostId, "user_id", reaction.UserId, "error", fmt.Errorf("post lookup returned no post"))
		return
	}
	inScope, err := p.channelInScope(post.ChannelId, config, botID)
	if err != nil || !inScope {
		return
	}
	if appErr := p.API.RemoveReaction(reaction); appErr != nil {
		p.reporter.Error(p.API, botID, config.ErrorChannelID, "Could not remove Föhseriet reaction", "post_id", reaction.PostId, "channel_id", post.ChannelId, "user_id", reaction.UserId, "error", appErr)
		return
	}
	p.audit(config, botID, "Unauthorized emoji reaction removed.", reaction.UserId, post.ChannelId, reaction.PostId)
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	if dashboard.ServeStatus(w, r, p.API, p.dashboardStatus) {
		return
	}
	http.NotFound(w, r)
}

func (p *Plugin) dashboardStatus(context.Context) []dashboard.StatusItem {
	config, _ := p.snapshot()
	scope := "All teams"
	if !config.AllTeams {
		scope = fmt.Sprintf("%d team(s)", len(config.Teams))
	}
	if config.IncludeDirectMessages {
		scope += " and direct messages"
	}
	rules := dashboard.StatusItem{Label: "Emoji rules", Value: fmt.Sprintf("%d", len(config.EmojiRules)), Level: dashboard.LevelInfo, Detail: scope}
	if config.EmojiEnabled && len(config.EmojiRules) == 0 {
		rules.Level = dashboard.LevelWarning
	}
	fohsare := dashboard.StatusItem{Label: "Föhsare", Value: fmt.Sprintf("%d", len(config.Fohsare)), Level: dashboard.LevelInfo}
	if config.StatusEnabled && len(config.Fohsare) == 0 {
		fohsare.Level = dashboard.LevelWarning
	}
	return []dashboard.StatusItem{
		p.configState.StatusItem(),
		dashboard.Feature("Emoji protection", config.EmojiEnabled),
		rules,
		dashboard.Feature("Online status", config.StatusEnabled),
		fohsare,
		dashboard.Channel("Error channel", config.ErrorChannelID),
		dashboard.Channel("Audit channel", config.AuditChannelID),
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
