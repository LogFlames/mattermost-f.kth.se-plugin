package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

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

func isJoinLeaveMessage(post *model.Post) bool {
	return post.Type == model.PostTypeJoinChannel || post.Type == model.PostTypeLeaveChannel ||
		post.Type == model.PostTypeAddToChannel || post.Type == model.PostTypeRemoveFromChannel
}

func (p *Plugin) filterJoinLeaveMessages(post *model.Post, configuration *configuration) (*model.Post, string) {
	p.channelsLock.RLock()
	enabled := p.joinLeaveFreeChannelIDs[post.ChannelId]
	p.channelsLock.RUnlock()
	if !enabled {
		return post, ""
	}

	if isJoinLeaveMessage(post) {
		return nil, "JoinLeaveFree: Join/Leave message in join/leave-free channel"
	}

	return post, ""
}

func (p *Plugin) handleJoinLeaveFreeUserJoinedChannel(channelMember *model.ChannelMember) bool {
	p.channelsLock.Lock()
	defer p.channelsLock.Unlock()
	if channelMember.UserId != p.joinLeaveFreeSelector || p.joinLeaveFreeSelector == "" {
		return false
	}
	if p.joinLeaveFreeChannelIDs == nil {
		p.joinLeaveFreeChannelIDs = make(map[string]bool)
	}
	p.joinLeaveFreeChannelIDs[channelMember.ChannelId] = true
	return true
}

const joinLeaveCleanupPageSize = 100

func (p *Plugin) joinLeaveActionEnabled(channelID, userID string, cleanup bool) bool {
	config := p.getConfiguration()
	if !config.JoinLeaveFree_OnOffBool || config.JoinLeaveFree_BotUserId != userID {
		return false
	}
	if cleanup && !config.JoinLeaveFree_Cleanup || !cleanup && !config.JoinLeaveFree_Admin {
		return false
	}
	p.channelsLock.RLock()
	defer p.channelsLock.RUnlock()
	return p.joinLeaveFreeSelector == userID && p.joinLeaveFreeChannelIDs[channelID]
}

func (p *Plugin) handleJoinLeaveFreeJoinActions(channelID, userID string) {
	if p.joinLeaveActionEnabled(channelID, userID, false) {
		p.promoteJoinLeaveSelector(channelID, userID)
	}
	if p.joinLeaveActionEnabled(channelID, userID, true) {
		p.cleanupJoinLeaveMessages(channelID, userID)
	}
}

func (p *Plugin) promoteJoinLeaveSelector(channelID, userID string) {
	member := p.joinLeaveSelectorMembership(channelID, userID)
	if member == nil {
		return
	}
	if member.SchemeAdmin {
		return
	}
	roles := member.GetRoles()
	if !slices.Contains(roles, model.ChannelAdminRoleId) {
		roles = append(roles, model.ChannelAdminRoleId)
	}
	if !p.joinLeaveActionEnabled(channelID, userID, false) {
		return
	}
	updated, err := p.API.UpdateChannelMemberRoles(channelID, userID, strings.Join(roles, " "))
	if err != nil {
		p.reportError("Could not confirm join/leave selector promotion; outcome may be unknown", "channel_id", channelID, "user_id", userID, "error", err)
		return
	}
	if updated == nil || !updated.SchemeAdmin {
		p.reportError("Join/leave selector promotion outcome is unknown", "channel_id", channelID, "user_id", userID, "error", errors.New("role update did not confirm channel admin"))
		return
	}
	p.audit(fmt.Sprintf("Promoted join/leave selector `%s` to channel admin in channel `%s`.", userID, channelID))
}

func (p *Plugin) joinLeaveSelectorMembership(channelID, userID string) *model.ChannelMember {
	member, err := p.API.GetChannelMember(channelID, userID)
	if err != nil {
		p.reportError("Could not load join/leave selector membership", "channel_id", channelID, "user_id", userID, "error", err)
		return nil
	}
	if member == nil {
		p.reportError("Could not load join/leave selector membership", "channel_id", channelID, "user_id", userID, "error", errors.New("membership lookup returned no result"))
	}
	return member
}

func (p *Plugin) cleanupJoinLeaveMessages(channelID, userID string) {
	if p.joinLeaveSelectorMembership(channelID, userID) == nil {
		return
	}
	var ids []string
	var before string
	for {
		if !p.joinLeaveActionEnabled(channelID, userID, true) {
			return
		}
		var list *model.PostList
		var err *model.AppError
		if before == "" {
			list, err = p.API.GetPostsForChannel(channelID, 0, joinLeaveCleanupPageSize)
		} else {
			list, err = p.API.GetPostsBefore(channelID, before, 0, joinLeaveCleanupPageSize)
		}
		if err != nil {
			p.reportError("Could not scan join/leave history", "channel_id", channelID, "user_id", userID, "error", err)
			return
		}
		if list == nil {
			p.reportError("Could not scan join/leave history", "channel_id", channelID, "user_id", userID, "error", errors.New("post lookup returned no result"))
			return
		}
		for _, id := range list.Order {
			post := list.Posts[id]
			if post == nil || post.Id != id || post.ChannelId != channelID {
				p.reportError("Could not scan join/leave history", "channel_id", channelID, "post_id", id, "error", errors.New("post lookup returned an invalid post"))
				return
			}
			if isJoinLeaveMessage(post) {
				ids = append(ids, id)
			}
		}
		if len(list.Order) < joinLeaveCleanupPageSize {
			break
		}
		next := list.Order[len(list.Order)-1]
		if next == "" || next == before {
			p.reportError("Could not scan join/leave history", "channel_id", channelID, "error", errors.New("post pagination did not advance"))
			return
		}
		before = next
	}

	deleted := 0
	for _, id := range ids {
		if !p.joinLeaveActionEnabled(channelID, userID, true) {
			if deleted > 0 {
				p.reportError("Join/leave history cleanup stopped; cleanup is partial", "channel_id", channelID, "user_id", userID, "deleted", deleted)
			}
			return
		}
		if err := p.API.DeletePost(id); err != nil {
			p.reportError("Could not clean join/leave history; cleanup may be partial", "channel_id", channelID, "post_id", id, "user_id", userID, "error", err)
			return
		}
		deleted++
	}
	if deleted > 0 {
		p.audit(fmt.Sprintf("Deleted %d historical join/leave posts in channel `%s` when selector `%s` joined.", deleted, channelID, userID))
	}
}

func (p *Plugin) handleJoinLeaveFreeUserLeftChannel(channelMember *model.ChannelMember) {
	p.channelsLock.Lock()
	defer p.channelsLock.Unlock()
	if channelMember.UserId != p.joinLeaveFreeSelector || p.joinLeaveFreeSelector == "" {
		return
	}
	delete(p.joinLeaveFreeChannelIDs, channelMember.ChannelId)
}
