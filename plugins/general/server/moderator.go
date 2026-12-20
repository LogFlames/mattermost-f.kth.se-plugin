package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Plugin) moderatePostedMessage(post *model.Post, configuration *configuration) {
	if post == nil {
		return
	}
	if !slices.Contains(configuration.ModeratorBot_Channels, post.ChannelId) {
		return
	}

	if post.UserId == p.pluginBot.UserId {
		return
	}

	user, err := p.API.GetUser(post.UserId)
	if err != nil {
		p.reportError("Could not resolve message author for moderator", "post_id", post.Id, "user_id", post.UserId, "error", err)
		return
	}
	if user == nil {
		p.reportError("Could not resolve message author for moderator", "post_id", post.Id, "user_id", post.UserId, "error", "user lookup returned no user")
		return
	}
	if user.IsBot {
		return
	}

	if post.RootId != "" {
		return
	}

	if !strings.HasPrefix(post.Message, "#") || strings.HasPrefix(post.Message, "######") {
		if p.API.SendEphemeralPost(post.UserId, &model.Post{
			UserId:    p.pluginBot.UserId,
			ChannelId: post.ChannelId,
			Message: fmt.Sprintf("### Please include titles in your messages\n" +
				"To increase the readability of posts sent in ~evenemang and ~general, it is very helpful to include a title describing the subject of the message.\n" +
				"\n" +
				"In the future, please include a title on the following format with preferably three '#'s:\n" +
				"\n" +
				"```markdown\n" +
				"### Title here\n" +
				"\n" +
				"Text here...\n" +
				"```\n" +
				"\n" +
				"Consider editing in a title in the message you just sent.\n"),
		}) == nil {
			p.reportError("Could not send moderator reminder", "post_id", post.Id, "channel_id", post.ChannelId)
			return
		}
		p.audit(fmt.Sprintf("Moderator reminder sent to user `%s` for post `%s` in channel `%s`.", post.UserId, post.Id, post.ChannelId))
	}
}
