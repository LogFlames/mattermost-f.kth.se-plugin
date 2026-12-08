package main

import (
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const threadLockedEmoji = "thread-locked"

func (p *Plugin) checkThreadLocked(post *model.Post) string {
	reactions, err := p.API.GetReactions(post.RootId)
	if err != nil {
		p.reportError("Could not check thread locking", "root_id", post.RootId, "channel_id", post.ChannelId, "error", err)
		return ""
	}
	for _, reaction := range reactions {
		if reaction != nil && reaction.EmojiName == threadLockedEmoji {
			reason := "This thread is locked and does not accept new replies. You can instead try a direct message or another channel."
			if p.API.SendEphemeralPost(post.UserId, &model.Post{
				UserId: p.getThreadBotID(), ChannelId: post.ChannelId, RootId: post.RootId, Message: reason,
			}) == nil {
				p.reportError("Could not notify user about locked thread", "user_id", post.UserId, "root_id", post.RootId, "channel_id", post.ChannelId)
			}
			return reason
		}
	}
	return ""
}

func (p *Plugin) ReactionHasBeenAdded(_ *plugin.Context, reaction *model.Reaction) {
	if reaction == nil || !p.getConfiguration().ThreadLockingEnabled || reaction.EmojiName != threadLockedEmoji || reaction.UserId == p.getThreadBotID() {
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
	message := "The :thread-locked: reaction is reserved for thread locking."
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
	reactions, appErr := p.API.GetReactions(root.Id)
	if appErr != nil {
		return false, fmt.Errorf("load thread reactions: %w", appErr)
	}
	if locked {
		for _, reaction := range reactions {
			if reaction != nil && reaction.EmojiName == threadLockedEmoji && reaction.UserId == p.getThreadBotID() {
				return false, nil
			}
		}
		reaction, appErr := p.API.AddReaction(&model.Reaction{UserId: p.getThreadBotID(), PostId: root.Id, EmojiName: threadLockedEmoji})
		if appErr != nil {
			return false, fmt.Errorf("add thread locking reaction: %w", appErr)
		}
		if reaction == nil {
			return false, fmt.Errorf("add thread locking reaction returned no result (outcome unknown)")
		}
		return true, nil
	}
	changed := false
	for _, reaction := range reactions {
		if reaction == nil || reaction.EmojiName != threadLockedEmoji {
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
			return true, fmt.Errorf("verify thread unlock (outcome unknown): %w", appErr)
		}
		for _, reaction := range reactions {
			if reaction != nil && reaction.EmojiName == threadLockedEmoji {
				return true, fmt.Errorf("thread remains locked by a reaction")
			}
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
	if len(fields) < 2 || len(fields) > 3 || fields[0] != "/thread" || (fields[1] != "lock" && fields[1] != "unlock") {
		return reply("Usage: /thread lock|unlock [post-id]")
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
	locked := fields[1] == "lock"
	changed, err := p.setThreadLocked(root, locked)
	if err != nil {
		p.reportError("Could not change thread locking", "root_id", root.Id, "channel_id", root.ChannelId, "user_id", args.UserId, "error", err)
		return reply("Could not change thread locking; the outcome may be partial or unknown. Check the thread and server log.")
	}
	if changed {
		p.audit(fmt.Sprintf("User `%s` performed thread %s on root `%s` in channel `%s`.", args.UserId, fields[1], root.Id, root.ChannelId))
	}
	if locked {
		return reply("Thread is locked.")
	}
	return reply("Thread is unlocked.")
}
