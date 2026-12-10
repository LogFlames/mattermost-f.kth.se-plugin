package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/emoji"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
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

type typeLimits struct {
	RequireLock  channelTypeLimits `json:"require_lock"`
	Deny         channelTypeLimits `json:"deny"`
	AutoUnfollow *bool             `json:"auto_unfollow"`
}

type channelTypeLimits struct {
	Public  limitValues `json:"public"`
	Private limitValues `json:"private"`
}

func (v channelTypeLimits) get(channelType model.ChannelType, level mentionLevel) *int {
	if channelType == model.ChannelTypePrivate {
		return v.Private.get(level)
	}
	return v.Public.get(level)
}

type mentionLimitsConfig struct {
	Defaults typeLimits            `json:"defaults"`
	Teams    map[string]typeLimits `json:"teams"`
}

func rawConfigured(raw json.RawMessage) bool {
	trimmed := string(bytes.TrimSpace(raw))
	return trimmed != "" && trimmed != "null" && trimmed != `""`
}

// parseMentions decodes the structured mention settings. Errors only matter
// for enabled features, so disabled features never block configuration saves.
func (c *configuration) parseMentions() error {
	c.limits = mentionLimitsConfig{}
	if rawConfigured(c.MentionLimits_Config) {
		if err := json.Unmarshal(c.MentionLimits_Config, &c.limits); err != nil && c.MentionLimits_OnOffBool {
			return fmt.Errorf("invalid mention limits configuration: %w", err)
		}
	}
	if c.MentionLimits_OnOffBool {
		if err := c.limits.validateThresholds(); err != nil {
			return fmt.Errorf("invalid mention limits configuration: %w", err)
		}
	}
	return nil
}

// threshold resolves one configured value before applying lower-role allowances.
func (c mentionLimitsConfig) threshold(teamID string, channelType model.ChannelType, level mentionLevel, deny bool) int {
	value := builtinLimits[level]
	if deny {
		value = -1
		if level == levelUser {
			if channelType == model.ChannelTypePrivate {
				value = 100
			} else {
				value = 30
			}
		}
	}
	pick := func(t typeLimits) *int {
		if deny {
			return t.Deny.get(channelType, level)
		}
		return t.RequireLock.get(channelType, level)
	}
	if configured := pick(c.Defaults); configured != nil {
		value = *configured
	}
	if team, ok := c.Teams[teamID]; ok {
		if configured := pick(team); configured != nil {
			value = *configured
		}
	}
	return value
}

func (c mentionLimitsConfig) effectiveThreshold(teamID string, channelType model.ChannelType, level mentionLevel, deny bool) int {
	return mostPermissiveLimit(level, func(l mentionLevel) int {
		return c.threshold(teamID, channelType, l, deny)
	})
}

func mostPermissiveLimit(level mentionLevel, limit func(mentionLevel) int) int {
	best := 0
	for l := levelUser; l <= level; l++ {
		value := limit(l)
		if value < 0 {
			return -1
		}
		best = max(best, value)
	}
	return best
}

func (c mentionLimitsConfig) autoUnfollow(teamID string) bool {
	if team, ok := c.Teams[teamID]; ok && team.AutoUnfollow != nil {
		return *team.AutoUnfollow
	}
	return c.Defaults.AutoUnfollow == nil || *c.Defaults.AutoUnfollow
}

func (c mentionLimitsConfig) anyAutoUnfollow() bool {
	if c.Defaults.AutoUnfollow == nil || *c.Defaults.AutoUnfollow {
		return true
	}
	for _, team := range c.Teams {
		if team.AutoUnfollow != nil && *team.AutoUnfollow {
			return true
		}
	}
	return false
}

func (c mentionLimitsConfig) thresholdAction(teamID string, channelType model.ChannelType, level mentionLevel, members int64) mentionAction {
	deny := c.effectiveThreshold(teamID, channelType, level, true)
	if deny >= 0 && members > int64(deny) {
		return mentionReject
	}
	allow := c.effectiveThreshold(teamID, channelType, level, false)
	if allow >= 0 && members > int64(allow) {
		return mentionLock
	}
	return mentionAllow
}

func (c mentionLimitsConfig) validateThresholds() error {
	teams := []string{""}
	for teamID := range c.Teams {
		if !model.IsValidId(teamID) {
			return fmt.Errorf("invalid team ID %q", teamID)
		}
		teams = append(teams, teamID)
	}
	for _, teamID := range teams {
		for _, channelType := range []model.ChannelType{model.ChannelTypeOpen, model.ChannelTypePrivate} {
			for level := levelUser; level <= levelSystemAdmin; level++ {
				allow := c.threshold(teamID, channelType, level, false)
				deny := c.threshold(teamID, channelType, level, true)
				if allow < -1 || deny < -1 {
					return fmt.Errorf("limits must be -1 or nonnegative (team %q, channel type %q, role %d)", teamID, channelType, level)
				}
				if deny != -1 && (allow == -1 || allow > deny) {
					return fmt.Errorf("require-lock limit exceeds deny limit (team %q, channel type %q, role %d)", teamID, channelType, level)
				}
			}
		}
	}
	return nil
}

var (
	globalMentionPattern = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_.@/-])@(channel|all|here)(?:\.*(?:$|[^A-Za-z0-9_.-]))`)
	codeBlockPattern     = regexp.MustCompile("(?s)```.*?(?:```|$)")
	inlineCodePattern    = regexp.MustCompile("`[^`\n]*`")
)

// hasGlobalMention reports @channel, @all or @here outside code.
func hasGlobalMention(message string) bool {
	if !strings.Contains(message, "@") {
		return false
	}
	return globalMentionPattern.MatchString(withoutMentionCode(message))
}

func withoutMentionCode(message string) string {
	message = codeBlockPattern.ReplaceAllString(message, " ")
	return inlineCodePattern.ReplaceAllString(message, " ")
}

func globalMentions(message string) []string {
	message = withoutMentionCode(message)
	found := make(map[string]bool, 3)
	for {
		match := globalMentionPattern.FindStringSubmatchIndex(message)
		if match == nil {
			break
		}
		found["@"+strings.ToLower(message[match[2]:match[3]])] = true
		message = message[match[3]:]
	}
	var mentions []string
	for _, mention := range []string{"@channel", "@all", "@here"} {
		if found[mention] {
			mentions = append(mentions, mention)
		}
	}
	return mentions
}

func warningGlobalMention(message string) string {
	mentions := globalMentions(message)
	if len(mentions) == 0 {
		return ""
	}
	return mentions[0]
}

type mentionAction int

const (
	mentionAllow mentionAction = iota
	mentionReject
	mentionLock
)

type mentionDecision struct {
	Action      mentionAction
	Reason      string
	Layer       string
	MemberCount int64
	TeamID      string
}

func (p *Plugin) evaluateThresholdMentions(post *model.Post, config *configuration) mentionDecision {
	if post == nil || !config.MentionLimits_OnOffBool || strings.HasPrefix(post.Type, model.PostSystemMessagePrefix) || !hasGlobalMention(post.Message) {
		return mentionDecision{}
	}
	channel, appErr := p.API.GetChannel(post.ChannelId)
	if appErr != nil || channel == nil {
		p.reportError("Could not load channel for mention rules", "channel_id", post.ChannelId, "error", appErr)
		return mentionDecision{Action: mentionReject, Reason: unverifiedReason, Layer: "unverified"}
	}
	if channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate {
		return mentionDecision{}
	}
	stats, appErr := p.API.GetChannelStats(channel.Id)
	if appErr != nil || stats == nil {
		p.reportError("Could not load channel size for mention rules", "channel_id", channel.Id, "error", appErr)
		return mentionDecision{Action: mentionReject, Reason: unverifiedReason, Layer: "unverified"}
	}
	action := config.limits.thresholdAction(channel.TeamId, channel.Type, p.userLevel(post.UserId, channel), stats.MemberCount)
	mentionLocked := action != mentionAllow && p.threadAllowsMentions(post, post.RootId)
	if action == mentionLock && mentionLocked {
		action = mentionAllow
	}
	decision := mentionDecision{Action: action, Layer: "limit", TeamID: channel.TeamId, MemberCount: stats.MemberCount}
	if action == mentionReject {
		if mentionLocked {
			decision.Reason = threadLockedReason
		} else {
			mentions := globalMentions(post.Message)
			list := mentions[0]
			if len(mentions) > 1 {
				list = strings.Join(mentions[:len(mentions)-1], ", ") + " and " + mentions[len(mentions)-1]
			}
			decision.Reason = "Your message was not sent: You are not allowed to use " + list + " in a channel this large."
		}
	} else if action == mentionLock {
		decision.Reason = "Your message was not sent. Review the thread restriction before retrying."
	}
	return decision
}

const suggestAtChannel = " Use `/at-channel <message>` in a thread to share a link to it with the channel."

func (p *Plugin) canSuggestAtChannel(post *model.Post, config *configuration, teamID string) bool {
	if !config.AtChannel_OnOffBool || post.RootId == "" || teamID == "" ||
		!p.API.HasPermissionToChannel(post.UserId, post.ChannelId, model.PermissionCreatePost) {
		return false
	}
	root, err := p.threadRoot(post.RootId)
	if err != nil || root.Id != post.RootId || root.ChannelId != post.ChannelId {
		return false
	}
	team, appErr := p.API.GetTeam(teamID)
	serverConfig := p.API.GetConfig()
	return appErr == nil && team != nil && serverConfig != nil && serverConfig.ServiceSettings.SiteURL != nil &&
		strings.TrimSpace(*serverConfig.ServiceSettings.SiteURL) != ""
}

func (p *Plugin) interactiveMentionSession(context *plugin.Context, userID string) bool {
	if context == nil || context.SessionId == "" {
		return false
	}
	session, appErr := p.API.GetSession(context.SessionId)
	if appErr != nil || session == nil {
		p.reportError("Could not verify session for mention review", "user_id", userID, "error", appErr)
		return false
	}
	if session.UserId != userID || session.IsOAuth || session.Props[model.SessionPropType] == model.SessionTypeUserAccessToken ||
		session.Props[model.SessionPropIsBot] == model.SessionPropIsBotValue {
		return false
	}
	user, appErr := p.API.GetUser(userID)
	if appErr != nil || user == nil {
		p.reportError("Could not verify author for mention review", "user_id", userID, "error", appErr)
		return false
	}
	return !user.IsBot && user.DeleteAt == 0
}

func (p *Plugin) sendMentionReviewIfAvailable(
	post *model.Post, decision mentionDecision, config *configuration, context *plugin.Context, scheduled bool,
) bool {
	if post == nil || post.RootId == "" || !config.ThreadLockingEnabled || p.getThreadBotID() == "" ||
		!p.interactiveMentionSession(context, post.UserId) {
		return false
	}
	root, err := p.threadRoot(post.RootId)
	if err != nil {
		p.reportError("Could not resolve thread for mention review", "root_id", post.RootId, "channel_id", post.ChannelId, "error", err)
		return false
	}
	if root.Id != post.RootId || root.ChannelId != post.ChannelId ||
		!p.API.HasPermissionToChannel(post.UserId, post.ChannelId, model.PermissionCreatePost) {
		return false
	}
	if err := emoji.Require(p.API, threadMentionLockedEmoji); err != nil {
		p.reportError("Could not verify mention-lock emoji", "emoji", threadMentionLockedEmoji, "channel_id", post.ChannelId, "error", err)
		return false
	}
	var sendErr error
	if scheduled {
		sendErr = p.sendScheduledMentionReview(post, decision)
	} else {
		sendErr = p.sendMentionReview(post, decision)
	}
	if sendErr != nil {
		message := "Could not send mention review"
		if scheduled {
			message = "Could not send scheduled mention review"
		}
		p.reportError(message, "user_id", post.UserId, "channel_id", post.ChannelId, "root_id", post.RootId, "error", sendErr)
		return false
	}
	return true
}

func (p *Plugin) rejectThresholdMention(post *model.Post, config *configuration, context *plugin.Context, isEdit bool) (string, bool) {
	decision := p.evaluateThresholdMentions(post, config)
	if decision.Action == mentionAllow || (decision.Action == mentionLock && isEdit) {
		return "", false
	}
	if decision.Reason != threadLockedReason && p.canSuggestAtChannel(post, config, decision.TeamID) {
		decision.Reason += suggestAtChannel
	}
	if decision.Action == mentionLock && p.sendMentionReviewIfAvailable(post, decision, config, context, false) {
		return decision.Reason, true
	}
	if decision.Action == mentionLock && post.RootId == "" && config.limits.autoUnfollow(decision.TeamID) {
		if err := p.queueUnfollow(post, decision); err == nil {
			return "", false
		} else {
			p.reportError("Could not prepare automatic unfollow protection", "channel_id", post.ChannelId, "team_id", decision.TeamID, "user_id", post.UserId, "error", err)
		}
	}
	if decision.Action == mentionLock {
		if post.RootId == "" {
			decision.Reason = "Your message was not sent: this channel requires thread notification protection, which is currently unavailable for a new thread."
		} else {
			decision.Reason = "Your message was not sent: this mention requires thread-lock confirmation, which is unavailable for this post."
			if p.canSuggestAtChannel(post, config, decision.TeamID) {
				decision.Reason += suggestAtChannel
			}
		}
	}
	p.notifyMention(post, decision)
	p.audit(fmt.Sprintf("Mention rule `%s` rejected a post by user `%s` in channel `%s`.", decision.Layer, post.UserId, post.ChannelId))
	return decision.Reason, true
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

const unverifiedReason = "Your message was not sent: we could not check whether you may use @channel, @here or @all right now. Try again later or contact an administrator."

// notifyMention sends the author an explanation without quoting the message.
func (p *Plugin) notifyMention(post *model.Post, d mentionDecision) {
	if d.Reason == threadLockedReason {
		p.sendThreadLockNotice(post.UserId, post.ChannelId, post.RootId, d.Reason)
		return
	}
	if p.API.SendEphemeralPost(post.UserId, &model.Post{UserId: p.pluginBot.UserId, ChannelId: post.ChannelId, RootId: post.RootId, Message: d.Reason}) == nil {
		p.reportError("Could not notify user about mention rules", "user_id", post.UserId, "channel_id", post.ChannelId)
	}
}
