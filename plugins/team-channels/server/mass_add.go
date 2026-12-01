package main

import (
	"fmt"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

func (p *Plugin) massAddCommand() *model.Command {
	return &model.Command{
		Trigger:          "mass_add",
		AutoComplete:     true,
		AutoCompleteHint: "",
		AutoCompleteDesc: "Add all users of team to this channel",
	}
}

func (p *Plugin) executeMassAddCommand(c *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	channel, err := p.API.GetChannel(args.ChannelId)
	if err != nil {
		return nil, err
	}
	// The plugin RPC client returns nil, nil when its transport fails.
	if channel == nil {
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         "Could not load this channel. Please try again or contact a system admin.",
		}, nil
	}

	hasPerm := ((channel.Type == model.ChannelTypePrivate && p.API.HasPermissionToChannel(args.UserId, args.ChannelId, model.PermissionManagePrivateChannelMembers)) ||
		(channel.Type == model.ChannelTypeOpen && p.API.HasPermissionToChannel(args.UserId, args.ChannelId, model.PermissionManagePublicChannelMembers)))

	if !hasPerm {
		post := &model.Post{
			UserId:    p.pluginBot.UserId,
			ChannelId: args.ChannelId,
			Message:   "You do not have permission to add users to this channel.",
			Type:      model.PostTypeEphemeral,
		}
		if p.API.SendEphemeralPost(args.UserId, post) == nil {
			p.reportError("Could not send mass add result", "user_id", args.UserId, "channel_id", args.ChannelId)
			return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: post.Message}, nil
		}
		reporting.Debug(p.API, "Mass add denied", "user_id", args.UserId, "channel_id", args.ChannelId)
		return &model.CommandResponse{}, nil
	}

	users, err := p.API.GetUsersInTeam(args.TeamId, 0, 10000)
	if err != nil {
		return nil, err
	}

	reporting.Debug(p.API, "Starting mass add", "user_id", args.UserId, "channel_id", args.ChannelId, "user_count", len(users))
	added, failed, skipped := 0, 0, 0
	stopped := false
	for _, user := range users {
		if config := p.getConfiguration(); !config.Enabled || !config.MassAddEnabled {
			stopped = true
			break
		}
		if user.Id == args.UserId {
			skipped++
			continue // skip the command issuer
		}
		member, addErr := p.API.AddUserToChannel(args.ChannelId, user.Id, args.UserId)
		if addErr != nil {
			failed++
			p.reportError("Mass add could not add a user", "user_id", user.Id, "channel_id", args.ChannelId, "error", addErr.Error())
		} else if member == nil {
			failed++
			p.reportError("Mass add returned no membership", "user_id", user.Id, "channel_id", args.ChannelId)
		} else {
			added++
		}
	}

	message := fmt.Sprintf("Mass add: %d additions, %d failures, %d skipped.", added, failed, skipped)
	if stopped {
		message += " Stopped because the feature was disabled."
	}
	p.audit(fmt.Sprintf("User `%s` ran mass add in team `%s`, channel `%s`. %s", args.UserId, args.TeamId, args.ChannelId, message))
	post := &model.Post{
		UserId:    p.pluginBot.UserId,
		ChannelId: args.ChannelId,
		Message:   message,
		Type:      model.PostTypeEphemeral,
	}
	if p.API.SendEphemeralPost(args.UserId, post) == nil {
		p.reportError("Could not send mass add result", "user_id", args.UserId, "channel_id", args.ChannelId)
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: message}, nil
	}

	return &model.CommandResponse{}, nil
}
