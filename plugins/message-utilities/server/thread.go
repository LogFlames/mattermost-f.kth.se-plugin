package main

import (
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const threadBlockedEmoji = "thread-blocked"

func (p *Plugin) checkThreadBlocked(post *model.Post) string {
	reactions, err := p.API.GetReactions(post.RootId)
	if err != nil {
		p.reportError("Could not check thread blocking", "root_id", post.RootId, "channel_id", post.ChannelId, "error", err)
		return ""
	}
	for _, reaction := range reactions {
		if reaction != nil && reaction.EmojiName == threadBlockedEmoji {
			reason := "This thread is blocked and does not accept new replies. You can instead try a direct message or another channel."
			if p.API.SendEphemeralPost(post.UserId, &model.Post{
				UserId: p.getThreadBotID(), ChannelId: post.ChannelId, RootId: post.RootId, Message: reason,
			}) == nil {
				p.reportError("Could not notify user about blocked thread", "user_id", post.UserId, "root_id", post.RootId, "channel_id", post.ChannelId)
			}
			return reason
		}
	}
	return ""
}

func (p *Plugin) ReactionHasBeenAdded(_ *plugin.Context, reaction *model.Reaction) {
	if reaction == nil || !p.getConfiguration().ThreadBlockingEnabled || reaction.EmojiName != threadBlockedEmoji || reaction.UserId == p.getThreadBotID() {
		return
	}
	err := p.API.RemoveReaction(reaction)
	if err != nil {
		p.reportError("Could not remove reserved thread blocking reaction", "post_id", reaction.PostId, "user_id", reaction.UserId, "channel_id", reaction.ChannelId, "error", err)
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
	message := "The :thread-blocked: reaction is reserved for thread blocking."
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

func (p *Plugin) setThreadBlocked(root *model.Post, blocked bool) (bool, error) {
	reactions, appErr := p.API.GetReactions(root.Id)
	if appErr != nil {
		return false, fmt.Errorf("load thread reactions: %w", appErr)
	}
	if blocked {
		for _, reaction := range reactions {
			if reaction != nil && reaction.EmojiName == threadBlockedEmoji && reaction.UserId == p.getThreadBotID() {
				return false, nil
			}
		}
		reaction, appErr := p.API.AddReaction(&model.Reaction{UserId: p.getThreadBotID(), PostId: root.Id, EmojiName: threadBlockedEmoji})
		if appErr != nil {
			return false, fmt.Errorf("add thread blocking reaction: %w", appErr)
		}
		if reaction == nil {
			return false, fmt.Errorf("add thread blocking reaction returned no result (outcome unknown)")
		}
		return true, nil
	}
	changed := false
	for _, reaction := range reactions {
		if reaction == nil || reaction.EmojiName != threadBlockedEmoji {
			continue
		}
		if appErr = p.API.RemoveReaction(reaction); appErr != nil {
			return changed, fmt.Errorf("remove thread blocking reaction (changes may be partial): %w", appErr)
		}
		changed = true
	}
	if changed {
		reactions, appErr = p.API.GetReactions(root.Id)
		if appErr != nil {
			return true, fmt.Errorf("verify thread unblock (outcome unknown): %w", appErr)
		}
		for _, reaction := range reactions {
			if reaction != nil && reaction.EmojiName == threadBlockedEmoji {
				return true, fmt.Errorf("thread remains blocked by a reaction")
			}
		}
	}
	return changed, nil
}

func (p *Plugin) ExecuteCommand(_ *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	reply := func(text string) (*model.CommandResponse, *model.AppError) {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: text}, nil
	}
	if args == nil {
		return reply("Missing command.")
	}
	if !p.getConfiguration().ThreadBlockingEnabled {
		return reply("Thread blocking is disabled.")
	}
	if !p.API.HasPermissionTo(args.UserId, model.PermissionManageSystem) {
		return reply("Only system administrators can block or unblock threads.")
	}
	fields := strings.Fields(args.Command)
	if len(fields) < 2 || len(fields) > 3 || fields[0] != "/thread" || (fields[1] != "block" && fields[1] != "unblock") {
		return reply("Usage: /thread block|unblock [post-id]")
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
	blocked := fields[1] == "block"
	changed, err := p.setThreadBlocked(root, blocked)
	if err != nil {
		p.reportError("Could not change thread blocking", "root_id", root.Id, "channel_id", root.ChannelId, "user_id", args.UserId, "error", err)
		return reply("Could not change thread blocking; the outcome may be partial or unknown. Check the thread and server log.")
	}
	if changed {
		p.audit(fmt.Sprintf("User `%s` performed thread %s on root `%s` in channel `%s`.", args.UserId, fields[1], root.Id, root.ChannelId))
	}
	if blocked {
		return reply("Thread is blocked.")
	}
	return reply("Thread is unblocked.")
}
