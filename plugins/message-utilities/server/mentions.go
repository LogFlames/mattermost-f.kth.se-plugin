package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/teamchannels"
	"github.com/mattermost/mattermost/server/public/model"
)

const (
	modeReject  = "reject"
	modeSuggest = "suggest"
	modeLock    = "lock"
	modeAllow   = "allow"

	exemptNone         = "none"
	exemptChannelAdmin = "channel_admin"
	exemptTeamAdmin    = "team_admin"
	exemptSystemAdmin  = "system_admin"

	defaultChannelsTTL = time.Minute
)

type mentionLevel int

const (
	levelUser mentionLevel = iota
	levelChannelAdmin
	levelTeamAdmin
	levelSystemAdmin
)

// Built-in limits per level; a negative value means unrestricted.
var builtinLimits = [...]int{30, 100, 100, -1}

// limitValues holds nullable per-level limits; nil inherits.
type limitValues struct {
	User         *int `json:"user"`
	ChannelAdmin *int `json:"channel_admin"`
	TeamAdmin    *int `json:"team_admin"`
	SystemAdmin  *int `json:"sys_admin"`
}

func (v limitValues) get(level mentionLevel) *int {
	switch level {
	case levelUser:
		return v.User
	case levelChannelAdmin:
		return v.ChannelAdmin
	case levelTeamAdmin:
		return v.TeamAdmin
	default:
		return v.SystemAdmin
	}
}

// typeLimits is one configuration: the defaults or a team override. An empty
// Mode inherits from the defaults (which fall back to rejecting).
type typeLimits struct {
	Mode    string      `json:"mode"`
	Public  limitValues `json:"public"`
	Private limitValues `json:"private"`
}

type mentionLimitsConfig struct {
	Defaults typeLimits            `json:"defaults"`
	Teams    map[string]typeLimits `json:"teams"`
}

type mentionOverrideEntry struct {
	TeamID          string   `json:"team_id"`
	IncludeDefaults bool     `json:"include_default_channels"`
	ChannelIDs      []string `json:"channel_ids"`
	Exempt          string   `json:"exempt"`
	Mode            string   `json:"mode"`
}

func (e mentionOverrideEntry) exemptLevel() (mentionLevel, bool) {
	switch e.Exempt {
	case exemptChannelAdmin:
		return levelChannelAdmin, true
	case exemptTeamAdmin:
		return levelTeamAdmin, true
	case exemptSystemAdmin:
		return levelSystemAdmin, true
	}
	return 0, false
}

func rawConfigured(raw json.RawMessage) bool {
	trimmed := string(bytes.TrimSpace(raw))
	return trimmed != "" && trimmed != "null" && trimmed != `""`
}

// parseMentions decodes the structured mention settings. Errors only matter
// for enabled features, so disabled features never block configuration saves.
func (c *configuration) parseMentions() error {
	c.limits = mentionLimitsConfig{}
	c.overrides = nil
	if rawConfigured(c.MentionLimits_Config) {
		if err := json.Unmarshal(c.MentionLimits_Config, &c.limits); err != nil && c.MentionLimits_OnOffBool {
			return fmt.Errorf("invalid mention limits configuration: %w", err)
		}
	}
	if rawConfigured(c.MentionOverrides_Config) {
		if err := json.Unmarshal(c.MentionOverrides_Config, &c.overrides); err != nil {
			c.overrides = nil
			if c.MentionOverrides_OnOffBool {
				return fmt.Errorf("invalid mention override configuration: %w", err)
			}
		}
	}
	if !c.MentionOverrides_OnOffBool {
		return nil
	}
	teams := make(map[string]bool)
	channels := make(map[string]bool)
	for _, entry := range c.overrides {
		if !model.IsValidId(entry.TeamID) {
			return fmt.Errorf("invalid mention override configuration: team ID %q", entry.TeamID)
		}
		if teams[entry.TeamID] && entry.IncludeDefaults {
			return fmt.Errorf("invalid mention override configuration: default channels must be in the first selection for team %q", entry.TeamID)
		}
		teams[entry.TeamID] = true
		for _, id := range entry.ChannelIDs {
			if !model.IsValidId(id) || channels[id] {
				return fmt.Errorf("invalid mention override configuration: invalid or duplicate channel ID %q", id)
			}
			channels[id] = true
		}
		switch entry.Mode {
		case "", modeReject, modeSuggest, modeLock, modeAllow:
		default:
			return fmt.Errorf("invalid mention override configuration: mode %q", entry.Mode)
		}
		switch entry.Exempt {
		case "", exemptNone, exemptChannelAdmin, exemptTeamAdmin, exemptSystemAdmin:
		default:
			return fmt.Errorf("invalid mention override configuration: exempt role %q", entry.Exempt)
		}
	}
	return nil
}

func (c *configuration) mentionsEnabled() bool {
	return c.MentionLimits_OnOffBool || c.MentionOverrides_OnOffBool
}

// limitsMode returns the action for a team, falling back to the defaults.
func (c mentionLimitsConfig) limitsMode(teamID string) string {
	if override, ok := c.Teams[teamID]; ok && override.Mode != "" {
		return override.Mode
	}
	return c.Defaults.Mode
}

// effectiveLimit resolves the limit for a team and channel type; the user's
// level may use the most permissive limit of any level up to their own.
func (c mentionLimitsConfig) effectiveLimit(teamID string, channelType model.ChannelType, level mentionLevel) int {
	best := 0
	for l := levelUser; l <= level; l++ {
		value := builtinLimits[l]
		pick := func(t typeLimits) *int {
			if channelType == model.ChannelTypePrivate {
				return t.Private.get(l)
			}
			return t.Public.get(l)
		}
		if override, ok := c.Teams[teamID]; ok && pick(override) != nil {
			value = *pick(override)
		} else if pick(c.Defaults) != nil {
			value = *pick(c.Defaults)
		}
		if value < 0 {
			return -1
		}
		best = max(best, value)
	}
	return best
}

var (
	globalMentionPattern = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_.@/-])@(?:channel|all|here)(?:\.*(?:$|[^A-Za-z0-9_.-]))`)
	codeBlockPattern     = regexp.MustCompile("(?s)```.*?(?:```|$)")
	inlineCodePattern    = regexp.MustCompile("`[^`\n]*`")
)

// hasGlobalMention reports @channel, @all or @here outside code.
func hasGlobalMention(message string) bool {
	if !strings.Contains(message, "@") {
		return false
	}
	message = codeBlockPattern.ReplaceAllString(message, " ")
	message = inlineCodePattern.ReplaceAllString(message, " ")
	return globalMentionPattern.MatchString(message)
}

type mentionAction int

const (
	mentionAllow mentionAction = iota
	mentionReject
	mentionLock
)

type mentionDecision struct {
	Action mentionAction
	Reason string
	Layer  string
}

const suggestAtChannel = " Use `/at-channel <message>` in a thread to share a link to it with the channel."

func (p *Plugin) modeDecision(config *configuration, mode, layer, reason string, inThread bool) mentionDecision {
	switch mode {
	case modeSuggest:
		if inThread {
			reason += suggestAtChannel
		}
	case modeLock:
		if config.ThreadLockingEnabled && p.getThreadBotID() != "" {
			return mentionDecision{Action: mentionLock, Reason: "Your message was posted, but the thread was locked because it contains @channel, @here or @all.", Layer: layer}
		}
	}
	return mentionDecision{Action: mentionReject, Reason: reason, Layer: layer}
}

func (p *Plugin) isBot(userID string) bool {
	user, err := p.API.GetUser(userID)
	if err != nil || user == nil {
		p.reportError("Could not look up post author for mention rules", "user_id", userID, "error", err)
		return false
	}
	return user.IsBot
}

// userLevel returns the user's highest role, checking from the top and stopping early.
func (p *Plugin) userLevel(userID string, channel *model.Channel) mentionLevel {
	switch {
	case p.API.HasPermissionTo(userID, model.PermissionManageSystem):
		return levelSystemAdmin
	case channel.TeamId != "" && p.API.HasPermissionToTeam(userID, channel.TeamId, model.PermissionManageTeam):
		return levelTeamAdmin
	case p.API.HasPermissionToChannel(userID, channel.Id, model.PermissionManageChannelRoles):
		return levelChannelAdmin
	}
	return levelUser
}

type defaultChannelCache struct {
	mu      sync.Mutex
	ids     []string
	expires time.Time
}

// defaultChannelIDs returns the team/channels defaults, briefly cached so
// posts do not each cause an inter-plugin call.
func (p *Plugin) defaultChannelIDs() ([]string, bool) {
	p.defaultChannels.mu.Lock()
	defer p.defaultChannels.mu.Unlock()
	if time.Now().Before(p.defaultChannels.expires) {
		return p.defaultChannels.ids, true
	}
	response, err := teamchannels.GetDefaultChannels(p.API)
	if err != nil {
		p.reportError("Could not read default channels for mention overrides; mentions are rejected in affected teams", "error", err)
		return nil, false
	}
	ids := response.ChannelIDs
	if !response.Enabled {
		ids = nil
	}
	p.defaultChannels.ids = slices.Clone(ids)
	p.defaultChannels.expires = time.Now().Add(defaultChannelsTTL)
	return p.defaultChannels.ids, true
}

const unverifiedReason = "Your message was not sent: we could not check whether you may use @channel, @here or @all right now. Try again later or contact an administrator."

// evaluateMentions decides whether a post with a global mention is allowed.
func (p *Plugin) evaluateMentions(post *model.Post, config *configuration) mentionDecision {
	if post == nil || !config.mentionsEnabled() || strings.HasPrefix(post.Type, model.PostSystemMessagePrefix) || !hasGlobalMention(post.Message) {
		return mentionDecision{}
	}
	if p.isBot(post.UserId) {
		return mentionDecision{}
	}
	channel, err := p.API.GetChannel(post.ChannelId)
	if err != nil || channel == nil {
		p.reportError("Could not load channel for mention rules", "channel_id", post.ChannelId, "error", err)
		return mentionDecision{Action: mentionReject, Reason: unverifiedReason, Layer: "unverified"}
	}
	var level *mentionLevel
	userLevel := func() mentionLevel {
		if level == nil {
			l := p.userLevel(post.UserId, channel)
			level = &l
		}
		return *level
	}
	if config.MentionOverrides_OnOffBool {
		if d, matched := p.checkMentionOverride(channel, config, userLevel, post.RootId != ""); matched {
			return d
		}
	}
	if config.MentionLimits_OnOffBool {
		return p.checkMentionLimits(channel, config, userLevel, post.RootId != "")
	}
	return mentionDecision{}
}

func (p *Plugin) checkMentionOverride(channel *model.Channel, config *configuration, userLevel func() mentionLevel, inThread bool) (mentionDecision, bool) {
	var defaults *mentionOverrideEntry
	var entry *mentionOverrideEntry
	for i := range config.overrides {
		candidate := &config.overrides[i]
		if candidate.TeamID != channel.TeamId {
			continue
		}
		if slices.Contains(candidate.ChannelIDs, channel.Id) {
			entry = candidate
			break
		}
		if candidate.IncludeDefaults {
			defaults = candidate
		}
	}
	if entry == nil && defaults != nil {
		ids, ok := p.defaultChannelIDs()
		if !ok {
			return mentionDecision{Action: mentionReject, Reason: unverifiedReason, Layer: "unverified"}, true
		}
		if slices.Contains(ids, channel.Id) {
			entry = defaults
		}
	}
	if entry == nil {
		return mentionDecision{}, false
	}
	if entry.Mode == modeAllow {
		return mentionDecision{}, true
	}
	if exempt, ok := entry.exemptLevel(); ok && userLevel() >= exempt {
		return mentionDecision{}, true
	}
	return p.modeDecision(config, entry.Mode, "override", "You can't use @channel, @here or @all in this channel.", inThread), true
}

func (p *Plugin) checkMentionLimits(channel *model.Channel, config *configuration, userLevel func() mentionLevel, inThread bool) mentionDecision {
	if channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate {
		return mentionDecision{}
	}
	stats, err := p.API.GetChannelStats(channel.Id)
	if err != nil || stats == nil {
		p.reportError("Could not load channel size for mention rules", "channel_id", channel.Id, "error", err)
		return mentionDecision{Action: mentionReject, Reason: unverifiedReason, Layer: "unverified"}
	}
	// The user limit is the lowest any role can have, so skip role lookups when it already passes.
	if lowest := config.limits.effectiveLimit(channel.TeamId, channel.Type, levelUser); lowest < 0 || stats.MemberCount <= int64(lowest) {
		return mentionDecision{}
	}
	limit := config.limits.effectiveLimit(channel.TeamId, channel.Type, userLevel())
	if limit < 0 || stats.MemberCount <= int64(limit) {
		return mentionDecision{}
	}
	kind := "public"
	if channel.Type == model.ChannelTypePrivate {
		kind = "private"
	}
	return p.modeDecision(config, config.limits.limitsMode(channel.TeamId), "limit", fmt.Sprintf("You can't use @channel, @here or @all in a %s channel this large.", kind), inThread)
}

// notifyMention sends the author an explanation without quoting the message.
func (p *Plugin) notifyMention(post *model.Post, d mentionDecision) {
	if p.API.SendEphemeralPost(post.UserId, &model.Post{UserId: p.pluginBot.UserId, ChannelId: post.ChannelId, RootId: post.RootId, Message: d.Reason}) == nil {
		p.reportError("Could not notify user about mention rules", "user_id", post.UserId, "channel_id", post.ChannelId)
	}
}

func (p *Plugin) rejectMention(post *model.Post, config *configuration) (string, bool) {
	d := p.evaluateMentions(post, config)
	if d.Action != mentionReject {
		return "", false
	}
	p.notifyMention(post, d)
	p.audit(fmt.Sprintf("Mention rule `%s` rejected a post by user `%s` in channel `%s`.", d.Layer, post.UserId, post.ChannelId))
	return d.Reason, true
}

// lockMentionThread locks the thread of a post that was allowed in lock mode.
func (p *Plugin) lockMentionThread(post *model.Post, config *configuration) {
	if post == nil || !config.ThreadLockingEnabled || !config.mentionsEnabled() {
		return
	}
	d := p.evaluateMentions(post, config)
	if d.Action != mentionLock {
		return
	}
	rootID := post.RootId
	if rootID == "" {
		rootID = post.Id
	}
	changed, err := p.setThreadLocked(&model.Post{Id: rootID}, true)
	if err != nil {
		p.reportError("Could not lock thread after restricted mention (changes may be partial)", "root_id", rootID, "channel_id", post.ChannelId, "user_id", post.UserId, "error", err)
		return
	}
	if changed {
		p.audit(fmt.Sprintf("Mention rule `%s` locked thread `%s` in channel `%s` after a post by user `%s`.", d.Layer, rootID, post.ChannelId, post.UserId))
		p.notifyMention(post, d)
	}
}
