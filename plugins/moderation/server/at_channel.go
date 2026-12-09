package main

import (
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

const atChannelCommand = "/at-channel"

func (p *Plugin) executeAtChannel(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	reply := func(text string) (*model.CommandResponse, *model.AppError) {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: text}, nil
	}
	config := p.getConfiguration()
	if !config.AtChannel_OnOffBool {
		return reply("/at-channel is disabled.")
	}
	text := strings.TrimSpace(strings.TrimPrefix(args.Command, atChannelCommand))
	if text == "" || !model.IsValidId(args.RootId) {
		return reply("Usage: run /at-channel <text> inside a thread. It posts your text and a link to the thread in the channel.")
	}
	root, err := p.threadRoot(args.RootId)
	if err != nil {
		p.reportError("Could not resolve /at-channel thread", "post_id", args.RootId, "user_id", args.UserId, "error", err)
		return reply("Could not find the thread.")
	}
	if root.ChannelId != args.ChannelId || !p.API.HasPermissionToChannel(args.UserId, root.ChannelId, model.PermissionCreatePost) {
		return reply("You cannot post in this channel.")
	}
	channel, appErr := p.API.GetChannel(root.ChannelId)
	if appErr != nil || channel == nil || channel.TeamId == "" {
		if appErr != nil || channel == nil {
			p.reportError("Could not load /at-channel channel", "channel_id", root.ChannelId, "user_id", args.UserId, "error", appErr)
		}
		return reply("/at-channel is only available in team channels.")
	}
	team, appErr := p.API.GetTeam(channel.TeamId)
	if appErr != nil || team == nil {
		p.reportError("Could not load /at-channel team", "team_id", channel.TeamId, "user_id", args.UserId, "error", appErr)
		return reply("Could not link to the thread.")
	}
	var siteURL string
	if serverConfig := p.API.GetConfig(); serverConfig != nil && serverConfig.ServiceSettings.SiteURL != nil {
		siteURL = strings.TrimRight(*serverConfig.ServiceSettings.SiteURL, "/")
	}
	if siteURL == "" {
		p.reportError("Cannot create /at-channel link because the site URL is not configured", "channel_id", root.ChannelId)
		return reply("Could not link to the thread because the site URL is not configured.")
	}
	post := &model.Post{
		UserId:    args.UserId,
		ChannelId: root.ChannelId,
		Message:   fmt.Sprintf("%s\n\n%s/%s/pl/%s", text, siteURL, team.Name, root.Id),
	}
	// The same mention rules apply as for a regular post; the hooks enforce them again on creation.
	if reason, rejected := p.rejectThresholdMention(post, config, nil, false); rejected {
		return reply(reason)
	}
	if _, appErr := p.API.CreatePost(post); appErr != nil {
		p.reportError("Could not create /at-channel post", "root_id", root.Id, "channel_id", root.ChannelId, "user_id", args.UserId, "error", appErr)
		return reply("Could not post your message; check that it is not too long.")
	}
	p.audit(fmt.Sprintf("User `%s` used /at-channel on thread `%s` in channel `%s`.", args.UserId, root.Id, root.ChannelId))
	return reply("Posted in the channel with a link to this thread.")
}
