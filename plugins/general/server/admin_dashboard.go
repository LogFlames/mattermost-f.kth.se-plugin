package main

import (
	"context"
	"net/http"
	"slices"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
)

func eligibleMassAddChannel(channel *model.Channel, teamID string) bool {
	return channel.TeamId == teamID && channel.DeleteAt == 0 &&
		(channel.Type == model.ChannelTypeOpen || channel.Type == model.ChannelTypePrivate)
}

func (p *Plugin) serveAdminDashboard(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/admin/post-search" {
		p.serveAdminPostSearch(w, r)
		return
	}
	dashboard.Handler{
		API: p.API, Actions: []string{"mass_add", postSearchAction, townSquareSwitchAction, teamRenameAction},
		Options: p.adminOptions, Build: p.buildAdminPreview, Apply: p.applyAdminPreview,
		Lock: func(context.Context, dashboard.Input) (func(), *model.AppError) {
			p.adminActionLock.Lock()
			return p.adminActionLock.Unlock, nil
		},
		Report: func(message string) { p.reportError("Dashboard operation failed", "detail", message) },
		Audit:  p.audit,
		Available: func(action string) bool {
			config := p.getConfiguration()
			switch action {
			case "mass_add":
				return config.MassAddEnabled
			case postSearchAction:
				return config.PostSearchEnabled
			case townSquareSwitchAction:
				return config.TownSquareSwitchEnabled
			case teamRenameAction:
				return config.TeamRenameEnabled
			}
			return false
		},
	}.ServeHTTP(w, r)
}

// adminChannels lists the public channels of the team and the private
// channels the user belongs to.
func (p *Plugin) adminChannels(userID, teamID string) ([]*model.Channel, *model.AppError) {
	channels, err := p.API.GetChannelsForTeamForUser(teamID, userID, false)
	if err != nil {
		return nil, err
	}
	for page := 0; ; page++ {
		public, err := p.API.GetPublicChannelsForTeam(teamID, page, 100)
		if err != nil {
			return nil, err
		}
		for _, channel := range public {
			if !slices.ContainsFunc(channels, func(known *model.Channel) bool { return known.Id == channel.Id }) {
				channels = append(channels, channel)
			}
		}
		if len(public) < 100 {
			return channels, nil
		}
	}
}

func (p *Plugin) adminOptions(_ context.Context, userID, teamID string) (map[string]any, *model.AppError) {
	teamOptions, systemAdmin, err := dashboard.TeamOptions(p.API, userID)
	if err != nil {
		return nil, err
	}
	channelOptions := []map[string]any{}
	if teamID != "" {
		if !slices.ContainsFunc(teamOptions, func(team map[string]any) bool { return team["id"] == teamID }) {
			return nil, dashboard.Error(http.StatusForbidden, "You do not have access to this team.")
		}
		channels, err := p.adminChannels(userID, teamID)
		if err != nil {
			return nil, dashboard.Error(http.StatusInternalServerError, "Could not load this team's channels.")
		}
		for _, channel := range channels {
			if eligibleMassAddChannel(channel, teamID) {
				channelOptions = append(channelOptions, map[string]any{
					"id": channel.Id, "name": channel.DisplayName, "url_name": channel.Name, "private": channel.Type == model.ChannelTypePrivate,
					"category": channel.DefaultCategoryName, "can_add": dashboard.CanManageChannelMembers(p.API, userID, channel),
					"built_in": channel.Name == model.DefaultChannelName,
				})
			}
		}
	}
	return map[string]any{"system_admin": systemAdmin, "teams": teamOptions, "channels": channelOptions}, nil
}

func (p *Plugin) buildAdminPreview(ctx context.Context, userID string, input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	switch input.Action {
	case townSquareSwitchAction:
		return p.buildTownSquarePreview(ctx, input)
	case teamRenameAction:
		return p.buildTeamRenamePreview(input)
	}
	if input.Action != "mass_add" {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose an implemented dashboard action.")
	}
	if input.TeamID == "" {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose a team.")
	}
	team, err := p.API.GetTeam(input.TeamID)
	if err != nil || team == nil || team.DeleteAt != 0 {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose an active team.")
	}
	channel, err := p.API.GetChannel(input.ChannelID)
	if err != nil || channel == nil || !eligibleMassAddChannel(channel, input.TeamID) {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose an active public or private channel in this team.")
	}
	if !dashboard.CanManageChannelMembers(p.API, userID, channel) {
		return nil, dashboard.Error(http.StatusForbidden, "You do not have permission to add users to this channel.")
	}
	preview := &dashboard.Preview{
		Summary:  "Add current active members of " + team.DisplayName + " to " + channel.DisplayName + ".",
		Changes:  []dashboard.Change{},
		Warnings: []string{"Includes guests and bots. Existing members and the requesting user are skipped. Nobody is removed."},
	}
	if err := dashboard.AddMissingMembers(ctx, p.API, preview, input.TeamID, []*model.Channel{channel}, func(user *model.User) bool { return user.Id != userID }); err != nil {
		return nil, err
	}
	dashboard.SortChanges(preview)
	return preview, nil
}

func (p *Plugin) applyAdminPreview(ctx context.Context, userID string, input dashboard.Input, _ string, preview *dashboard.Preview) map[string]any {
	switch input.Action {
	case townSquareSwitchAction:
		return p.applyTownSquareSwitch(ctx, userID, input, preview)
	case teamRenameAction:
		return p.applyTeamRename(ctx, input, preview)
	}
	if len(preview.Changes) == 0 {
		return map[string]any{"completed": 0, "failed": 0, "queued": 0, "message": "Nothing to change."}
	}
	completed, failed := 0, 0
	for _, change := range preview.Changes {
		if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) || !p.getConfiguration().MassAddEnabled {
			failed = len(preview.Changes) - completed
			break
		}
		member, memberErr := p.API.GetTeamMember(input.TeamID, change.UserID)
		if memberErr != nil || member == nil || member.DeleteAt != 0 {
			failed++
			continue
		}
		user, userErr := p.API.GetUser(change.UserID)
		if userErr != nil || user == nil || user.DeleteAt != 0 {
			failed++
			continue
		}
		membership, err := p.API.AddUserToChannel(change.ChannelID, change.UserID, userID)
		if err != nil || membership == nil {
			failed++
		} else {
			completed++
		}
	}
	message := "Reviewed changes applied."
	if failed > 0 {
		message += " Some changes failed. Review a fresh preview before retrying."
	}
	return map[string]any{"completed": completed, "failed": failed, "queued": 0, "message": message}
}
