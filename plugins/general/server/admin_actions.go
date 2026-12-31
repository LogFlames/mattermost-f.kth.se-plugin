package main

import (
	"context"
	"net/http"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
)

const (
	townSquareSwitchAction = "town_square_switch"
	teamRenameAction       = "team_rename"
)

func (p *Plugin) activeTeam(teamID string) (*model.Team, *model.AppError) {
	if teamID == "" {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose a team.")
	}
	team, err := p.API.GetTeam(teamID)
	if err != nil || team == nil || team.DeleteAt != 0 {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose an active team.")
	}
	return team, nil
}

func normalizedName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// townSquareChannels returns the current Town Square and the channel that should replace it.
func (p *Plugin) townSquareChannels(input dashboard.Input) (*model.Channel, *model.Channel, *model.AppError) {
	current, err := p.API.GetChannelByName(input.TeamID, model.DefaultChannelName, false)
	if err != nil || current == nil {
		return nil, nil, dashboard.Error(http.StatusConflict, "This team has no active Town Square channel.")
	}
	target, err := p.API.GetChannel(input.ChannelID)
	if err != nil || target == nil || target.TeamId != input.TeamID || target.DeleteAt != 0 || target.Type != model.ChannelTypeOpen {
		return nil, nil, dashboard.Error(http.StatusBadRequest, "Choose an active public channel in this team.")
	}
	if target.Id == current.Id {
		return nil, nil, dashboard.Error(http.StatusBadRequest, "This channel is already Town Square.")
	}
	return current, target, nil
}

func (p *Plugin) buildTownSquarePreview(ctx context.Context, input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	team, appErr := p.activeTeam(input.TeamID)
	if appErr != nil {
		return nil, appErr
	}
	current, target, appErr := p.townSquareChannels(input)
	if appErr != nil {
		return nil, appErr
	}
	name := normalizedName(input.Name)
	if !model.IsValidChannelIdentifier(name) || len(name) > model.ChannelNameMaxLength || name == model.DefaultChannelName {
		return nil, dashboard.Error(http.StatusBadRequest, "Enter a new URL name for the current Town Square using lowercase letters, numbers, hyphens and underscores.")
	}
	if existing, err := p.API.GetChannelByName(input.TeamID, name, true); err == nil && existing != nil {
		return nil, dashboard.Error(http.StatusConflict, "Another channel in this team already uses that URL name.")
	} else if err != nil && err.StatusCode != http.StatusNotFound {
		return nil, dashboard.Error(http.StatusInternalServerError, "Could not check whether the URL name is available.")
	}
	preview := &dashboard.Preview{
		Summary: "Make " + target.DisplayName + " the Town Square of " + team.DisplayName + " and add current team members to it.",
		Changes: []dashboard.Change{
			{Kind: "channel_name", ChannelID: current.Id, Channel: current.DisplayName, Before: current.Name, After: name},
			{Kind: "channel_name", ChannelID: target.Id, Channel: target.DisplayName, Before: target.Name, After: model.DefaultChannelName},
		},
		Warnings: []string{
			"Links that use the old channel URLs stop working. Display names are unchanged.",
			"Guests are not added, matching how Mattermost adds new team members to Town Square. Bots are added. Nobody is removed from the old Town Square.",
			"Each addition may post a join message in the channel.",
		},
	}
	members := &dashboard.Preview{Changes: []dashboard.Change{}}
	if err := dashboard.AddMissingMembers(ctx, p.API, members, input.TeamID, []*model.Channel{target}, func(user *model.User) bool { return !user.IsGuest() }); err != nil {
		return nil, err
	}
	dashboard.SortChanges(members)
	preview.Changes = append(preview.Changes, members.Changes...)
	return preview, nil
}

func (p *Plugin) renameChannel(channelID, name string) *model.AppError {
	channel, err := p.API.GetChannel(channelID)
	if err != nil {
		return err
	}
	channel.Name = name
	_, err = p.API.UpdateChannel(channel)
	return err
}

func (p *Plugin) applyTownSquareSwitch(ctx context.Context, userID string, input dashboard.Input, preview *dashboard.Preview) map[string]any {
	failed := func(message string) map[string]any {
		return map[string]any{"completed": 0, "failed": len(preview.Changes), "queued": 0, "message": message}
	}
	if len(preview.Changes) < 2 || ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) || !p.getConfiguration().TownSquareSwitchEnabled {
		return failed("Nothing was changed.")
	}
	current, target := preview.Changes[0], preview.Changes[1]
	if err := p.renameChannel(current.ChannelID, current.After); err != nil {
		p.reportError("Could not rename the current Town Square", "channel_id", current.ChannelID, "error", err)
		return failed("Could not rename the current Town Square. Nothing was changed.")
	}
	if err := p.renameChannel(target.ChannelID, model.DefaultChannelName); err != nil {
		p.reportError("Could not rename the new Town Square", "channel_id", target.ChannelID, "error", err)
		if rollbackErr := p.renameChannel(current.ChannelID, model.DefaultChannelName); rollbackErr != nil {
			p.reportError("Could not restore the previous Town Square", "channel_id", current.ChannelID, "error", rollbackErr)
			return failed("Could not switch Town Square, and restoring the previous Town Square failed. The team has no Town Square; fix it before retrying.")
		}
		return failed("Could not switch Town Square. The previous Town Square was restored.")
	}
	completed, failedCount := 2, 0
	for _, change := range preview.Changes[2:] {
		if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) || !p.getConfiguration().TownSquareSwitchEnabled {
			failedCount = len(preview.Changes) - completed
			break
		}
		member, memberErr := p.API.GetTeamMember(input.TeamID, change.UserID)
		if memberErr != nil || member == nil || member.DeleteAt != 0 {
			failedCount++
			continue
		}
		if membership, err := p.API.AddUserToChannel(change.ChannelID, change.UserID, userID); err != nil || membership == nil {
			failedCount++
		} else {
			completed++
		}
	}
	message := "Town Square switched and team members added."
	if failedCount > 0 {
		message = "Town Square switched, but some members could not be added. Review a fresh Add team members preview for the new Town Square."
	}
	return map[string]any{"completed": completed, "failed": failedCount, "queued": 0, "message": message}
}

func (p *Plugin) buildTeamRenamePreview(input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	team, appErr := p.activeTeam(input.TeamID)
	if appErr != nil {
		return nil, appErr
	}
	name := normalizedName(input.Name)
	if name == team.Name {
		return nil, dashboard.Error(http.StatusBadRequest, "The team already uses that URL name.")
	}
	if !model.IsValidTeamName(name) || model.IsReservedTeamName(name) {
		return nil, dashboard.Error(http.StatusBadRequest, "Enter a valid, unreserved team URL name: 2–64 lowercase letters, numbers and hyphens, starting with a letter.")
	}
	if existing, err := p.API.GetTeamByName(name); err == nil && existing != nil {
		return nil, dashboard.Error(http.StatusConflict, "Another team already uses that URL name.")
	} else if err != nil && err.StatusCode != http.StatusNotFound {
		return nil, dashboard.Error(http.StatusInternalServerError, "Could not check whether the URL name is available.")
	}
	return &dashboard.Preview{
		Summary:  "Change the URL name of " + team.DisplayName + ".",
		Changes:  []dashboard.Change{{Kind: "team_name", Channel: team.DisplayName, Before: team.Name, After: name}},
		Warnings: []string{"Links and bookmarks that use the old team URL stop working. The display name is unchanged."},
	}, nil
}

func (p *Plugin) applyTeamRename(ctx context.Context, input dashboard.Input, preview *dashboard.Preview) map[string]any {
	if len(preview.Changes) != 1 || ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) || !p.getConfiguration().TeamRenameEnabled {
		return map[string]any{"completed": 0, "failed": 1, "queued": 0, "message": "Nothing was changed."}
	}
	team, err := p.API.GetTeam(input.TeamID)
	if err == nil {
		team.Name = preview.Changes[0].After
		_, err = p.API.UpdateTeam(team)
	}
	if err != nil {
		p.reportError("Could not rename team", "team_id", input.TeamID, "error", err)
		return map[string]any{"completed": 0, "failed": 1, "queued": 0, "message": "Could not change the team URL name."}
	}
	return map[string]any{"completed": 1, "failed": 0, "queued": 0, "message": "Team URL name changed."}
}
