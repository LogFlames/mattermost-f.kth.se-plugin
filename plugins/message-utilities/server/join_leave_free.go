package main

import (
	"errors"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Plugin) setupJoinLeaveFreeChannelIDs(configuration *configuration) error {
	reporting.Debug(p.API, "Setting up join and leave message filtering")
	channelsByID := make(map[string]bool)

	if configuration.JoinLeaveFree_BotUserId == "" {
		p.reportError("JoinLeaveFree: Bot User ID is not set")
		return errors.New("JoinLeaveFree: Bot User ID is not set")
	}

	p.channelsLock.Lock()
	defer p.channelsLock.Unlock()
	teams, err := p.API.GetTeamsForUser(configuration.JoinLeaveFree_BotUserId)
	if err != nil {
		p.reportError("JoinLeaveFree: Failed to get teams for bot user", "user_id", configuration.JoinLeaveFree_BotUserId, "error", err)
		return errors.New("JoinLeaveFree: Failed to get teams for bot user")
	}

	for _, team := range teams {
		channels, err := p.API.GetChannelsForTeamForUser(team.Id, configuration.JoinLeaveFree_BotUserId, false)
		if err != nil {
			p.reportError("JoinLeaveFree: Failed to get channels for team", "team_id", team.Id, "user_id", configuration.JoinLeaveFree_BotUserId, "error", err)
			return errors.New("JoinLeaveFree: Failed to get channels for team")
		}

		for _, channel := range channels {
			channelsByID[channel.Id] = true
		}
	}

	p.joinLeaveFreeChannelIDs = channelsByID
	p.joinLeaveFreeSelector = configuration.JoinLeaveFree_BotUserId
	return nil
}

func (p *Plugin) filterJoinLeaveMessages(post *model.Post, configuration *configuration) (*model.Post, string) {
	p.channelsLock.RLock()
	enabled := p.joinLeaveFreeChannelIDs[post.ChannelId]
	p.channelsLock.RUnlock()
	if !enabled {
		return post, ""
	}

	if post.Type == "system_join_channel" || post.Type == "system_leave_channel" || post.Type == "system_add_to_channel" || post.Type == "system_remove_from_channel" {
		return nil, "JoinLeaveFree: Join/Leave message in join/leave-free channel"
	}

	return post, ""
}

func (p *Plugin) handleJoinLeaveFreeUserJoinedChannel(channelMember *model.ChannelMember) {
	p.channelsLock.Lock()
	defer p.channelsLock.Unlock()
	if channelMember.UserId != p.joinLeaveFreeSelector || p.joinLeaveFreeSelector == "" {
		return
	}
	if p.joinLeaveFreeChannelIDs == nil {
		p.joinLeaveFreeChannelIDs = make(map[string]bool)
	}
	p.joinLeaveFreeChannelIDs[channelMember.ChannelId] = true
}

func (p *Plugin) handleJoinLeaveFreeUserLeftChannel(channelMember *model.ChannelMember) {
	p.channelsLock.Lock()
	defer p.channelsLock.Unlock()
	if channelMember.UserId != p.joinLeaveFreeSelector || p.joinLeaveFreeSelector == "" {
		return
	}
	delete(p.joinLeaveFreeChannelIDs, channelMember.ChannelId)
}
