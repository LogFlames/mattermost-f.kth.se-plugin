package main

import (
	"fmt"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/emoji"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mentions"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	threadLockedEmoji        = "thread-locked"
	threadMentionLockedEmoji = "thread-locked-allow-at-channel"
	threadLockedReason       = "This thread is locked and does not accept new replies. You can instead try a direct message or another channel."
)

func threadLockModes(reactions []*model.Reaction) (full, mentionsOnly bool) {
	for _, reaction := range reactions {
		if reaction != nil {
			full = full || reaction.EmojiName == threadLockedEmoji
			mentionsOnly = mentionsOnly || reaction.EmojiName == threadMentionLockedEmoji
		}
	}
	return full, mentionsOnly
}

func (p *Plugin) sendThreadLockNotice(userID, channelID, rootID, message string) bool {
	botID := p.getThreadBotID()
	if botID == "" || p.API.SendEphemeralPost(userID, &model.Post{
		UserId: botID, ChannelId: channelID, RootId: rootID, Message: message,
	}) == nil {
		p.reportError("Could not send thread locking notice", "user_id", userID, "root_id", rootID, "channel_id", channelID)
		return false
	}
	return true
}

func (p *Plugin) threadAllowsMentions(post *model.Post, rootID string) bool {
	if rootID == "" || p.getThreadBotID() == "" || !p.getConfiguration().ThreadLockingEnabled {
		return false
	}
	root, appErr := p.API.GetPost(rootID)
	if appErr != nil || root == nil {
		p.reportError("Could not verify thread for mention allowance", "root_id", rootID, "channel_id", post.ChannelId, "error", appErr)
		return false
	}
	if root.RootId != "" || root.ChannelId != post.ChannelId || root.DeleteAt != 0 {
		return false
	}
	reactions, appErr := p.API.GetReactions(rootID)
	if appErr != nil {
		p.reportError("Could not check thread mention allowance", "root_id", rootID, "channel_id", post.ChannelId, "error", appErr)
		return false
	}
	full, _ := threadLockModes(reactions)
	if full {
		return false
	}
	for _, reaction := range reactions {
		if reaction != nil && reaction.UserId == p.getThreadBotID() && reaction.EmojiName == threadMentionLockedEmoji {
			return true
		}
	}
	return false
}

func (p *Plugin) checkThreadLocked(post *model.Post) string {
	reactions, err := p.API.GetReactions(post.RootId)
	if err != nil {
		p.reportError("Could not check thread locking", "root_id", post.RootId, "channel_id", post.ChannelId, "error", err)
		return ""
	}
	full, mentionsOnly := threadLockModes(reactions)
	if full || (mentionsOnly && !mentions.HasGlobal(post.Message)) {
		reason := threadLockedReason
		if !full {
			reason = "This thread only accepts replies containing @channel, @all or @here."
			config := p.getConfiguration()
			if config.MentionLimits_OnOffBool && post.ChannelId != config.ErrorChannelID && post.ChannelId != config.AuditChannelID {
				mentionPost := post.Clone()
				mentionPost.Message = "@channel"
				decision := p.evaluateThresholdMentions(mentionPost, config)
				if decision.Action == mentionReject && decision.Layer == "limit" {
					reason = threadLockedReason
				}
			}
		}
		p.sendThreadLockNotice(post.UserId, post.ChannelId, post.RootId, reason)
		return reason
	}
	return ""
}

func (p *Plugin) ReactionHasBeenAdded(_ *plugin.Context, reaction *model.Reaction) {
	if reaction == nil || !p.getConfiguration().ThreadLockingEnabled || (reaction.EmojiName != threadLockedEmoji && reaction.EmojiName != threadMentionLockedEmoji) || reaction.UserId == p.getThreadBotID() {
		return
	}
	err := p.API.RemoveReaction(reaction)
	if err != nil {
		p.reportError("Could not remove reserved thread locking reaction", "post_id", reaction.PostId, "user_id", reaction.UserId, "channel_id", reaction.ChannelId, "error", err)
	}
	channelID := reaction.ChannelId
	if channelID == "" {
		post, postErr := p.API.GetPost(reaction.PostId)
		if postErr != nil {
			p.reportError("Could not locate reserved reaction for notification", "post_id", reaction.PostId, "user_id", reaction.UserId, "error", postErr)
			return
		}
		if post == nil {
			p.reportError("Could not locate reserved reaction for notification", "post_id", reaction.PostId, "user_id", reaction.UserId, "error", "post lookup returned no post")
			return
		}
		channelID = post.ChannelId
	}
	message := fmt.Sprintf("The :%s: reaction is reserved for thread locking.", reaction.EmojiName)
	if err != nil {
		message += " Your reaction could not be removed; contact a system administrator."
	} else {
		message += " Your reaction was removed."
	}
	if p.API.SendEphemeralPost(reaction.UserId, &model.Post{UserId: p.pluginBot.UserId, ChannelId: channelID, Message: message}) == nil {
		p.reportError("Could not notify user about reserved reaction", "post_id", reaction.PostId, "user_id", reaction.UserId, "channel_id", channelID)
	}
}

func (p *Plugin) threadRoot(postID string) (*model.Post, error) {
	post, err := p.API.GetPost(postID)
	if err != nil {
		return nil, fmt.Errorf("load target post: %w", err)
	}
	if post == nil || post.DeleteAt != 0 {
		return nil, fmt.Errorf("target post is unavailable")
	}
	if post.RootId == "" {
		return post, nil
	}
	root, err := p.API.GetPost(post.RootId)
	if err != nil {
		return nil, fmt.Errorf("load thread root: %w", err)
	}
	if root == nil || root.DeleteAt != 0 || root.RootId != "" || root.ChannelId != post.ChannelId {
		return nil, fmt.Errorf("thread root is unavailable")
	}
	return root, nil
}

func (p *Plugin) setThreadLocked(root *model.Post, locked bool) (bool, error) {
	mode := ""
	if locked {
		mode = threadLockedEmoji
	}
	return p.setThreadLockMode(root, mode, false)
}

func (p *Plugin) setThreadLockMode(root *model.Post, mode string, preserveFull bool) (bool, error) {
	reactions, appErr := p.API.GetReactions(root.Id)
	if appErr != nil {
		return false, fmt.Errorf("load thread reactions: %w", appErr)
	}
	if preserveFull {
		for _, reaction := range reactions {
			if reaction != nil && reaction.EmojiName == threadLockedEmoji {
				return false, nil
			}
		}
	}
	if mode != "" {
		if err := emoji.Require(p.API, mode); err != nil {
			return false, err
		}
	}
	changed := false
	hasMode := false
	for _, reaction := range reactions {
		if reaction != nil && reaction.EmojiName == mode && reaction.UserId == p.getThreadBotID() {
			hasMode = true
		}
	}
	if mode != "" && !hasMode {
		reaction, appErr := p.API.AddReaction(&model.Reaction{UserId: p.getThreadBotID(), PostId: root.Id, EmojiName: mode})
		if appErr != nil {
			return false, fmt.Errorf("add thread locking reaction: %w", appErr)
		}
		if reaction == nil {
			return false, fmt.Errorf("add thread locking reaction returned no result (outcome unknown)")
		}
		changed = true
	}
	for _, reaction := range reactions {
		if reaction == nil || (reaction.EmojiName != threadLockedEmoji && reaction.EmojiName != threadMentionLockedEmoji) || (reaction.EmojiName == mode && reaction.UserId == p.getThreadBotID()) {
			continue
		}
		if appErr = p.API.RemoveReaction(reaction); appErr != nil {
			return changed, fmt.Errorf("remove thread locking reaction (changes may be partial): %w", appErr)
		}
		changed = true
	}
	if changed {
		reactions, appErr = p.API.GetReactions(root.Id)
		if appErr != nil {
			return true, fmt.Errorf("verify thread locking (outcome unknown): %w", appErr)
		}
		found := mode == ""
		for _, reaction := range reactions {
			if reaction == nil || (reaction.EmojiName != threadLockedEmoji && reaction.EmojiName != threadMentionLockedEmoji) {
				continue
			}
			if reaction.EmojiName != mode || reaction.UserId != p.getThreadBotID() {
				return true, fmt.Errorf("thread retains an unexpected locking reaction")
			}
			found = true
		}
		if !found {
			return true, fmt.Errorf("thread locking reaction is missing")
		}
	}
	return changed, nil
}

func (p *Plugin) ExecuteCommand(_ *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	if args != nil && (args.Command == atChannelCommand || strings.HasPrefix(args.Command, atChannelCommand+" ") || strings.HasPrefix(args.Command, atChannelCommand+"\n")) {
		return p.executeAtChannel(args)
	}
	reply := func(text string) (*model.CommandResponse, *model.AppError) {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: text}, nil
	}
	if args == nil {
		return reply("Missing command.")
	}
	if !p.getConfiguration().ThreadLockingEnabled {
		return reply("Thread locking is disabled.")
	}
	if !p.API.HasPermissionTo(args.UserId, model.PermissionManageSystem) {
		return reply("Only system administrators can lock or unlock threads.")
	}
	fields := strings.Fields(args.Command)
	if len(fields) < 2 || len(fields) > 3 || fields[0] != "/thread" || (fields[1] != "lock" && fields[1] != "lock-but-allow-channel" && fields[1] != "unlock") {
		return reply("Usage: /thread lock|lock-but-allow-channel|unlock [post-id]")
	}
	target := args.RootId
	if len(fields) == 3 {
		target = fields[2]
	}
	if !model.IsValidId(target) {
		return reply("Run this command in a thread or specify a valid post ID.")
	}
	root, err := p.threadRoot(target)
	if err != nil {
		p.reportError("Could not resolve thread command target", "post_id", target, "user_id", args.UserId, "error", err)
		return reply("Could not find the requested thread.")
	}
	if (len(fields) == 2 && root.ChannelId != args.ChannelId) || !p.API.HasPermissionToChannel(args.UserId, root.ChannelId, model.PermissionReadChannel) {
		return reply("You cannot access the requested thread.")
	}
	mode := ""
	switch fields[1] {
	case "lock":
		mode = threadLockedEmoji
	case "lock-but-allow-channel":
		mode = threadMentionLockedEmoji
	}
	if mode == threadMentionLockedEmoji {
		if err := emoji.Require(p.API, mode); err != nil {
			p.reportError("Could not verify mention-permitting thread lock emoji", "emoji", mode, "user_id", args.UserId, "error", err)
			return reply("Could not verify the :thread-locked-allow-at-channel: custom emoji. Check that it exists and try again.")
		}
	}
	changed, err := p.setThreadLockMode(root, mode, false)
	if err != nil {
		p.reportError("Could not change thread locking", "root_id", root.Id, "channel_id", root.ChannelId, "user_id", args.UserId, "error", err)
		return reply("Could not change thread locking; the outcome may be partial or unknown. Check the thread and server log.")
	}
	if changed {
		p.audit(fmt.Sprintf("User `%s` performed thread %s on root `%s` in channel `%s`.", args.UserId, fields[1], root.Id, root.ChannelId))
	}
	if mode != "" {
		message := "Thread is locked."
		if mode == threadMentionLockedEmoji {
			message = "Thread is locked except for replies containing @channel, @all or @here."
		}
		if !p.sendThreadLockNotice(args.UserId, args.ChannelId, args.RootId, message) {
			return reply("Could not send confirmation; check the thread and server log.")
		}
		return reply("")
	}
	return reply("Thread is unlocked.")
}
