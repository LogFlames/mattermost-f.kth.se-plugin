package dashboard

import (
	"context"
	"net/http"
	"sort"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

// MaxChanges bounds a single reviewed preview.
const MaxChanges = 10000

// Error builds the AppError returned by dashboard operations.
func Error(status int, message string) *model.AppError {
	return model.NewAppError("adminDashboard", "plugin.admin_dashboard", nil, message, status)
}

// SortChanges orders changes deterministically so fingerprints are stable.
func SortChanges(preview *Preview) {
	sort.Slice(preview.Changes, func(i, j int) bool {
		a, b := preview.Changes[i], preview.Changes[j]
		return a.ChannelID+"\x00"+a.UserID+"\x00"+a.Kind < b.ChannelID+"\x00"+b.UserID+"\x00"+b.Kind
	})
}

// CanManageChannelMembers reports whether the user can add members to the channel.
func CanManageChannelMembers(api plugin.API, userID string, channel *model.Channel) bool {
	permission := model.PermissionManagePublicChannelMembers
	if channel.Type == model.ChannelTypePrivate {
		permission = model.PermissionManagePrivateChannelMembers
	}
	return api.HasPermissionToChannel(userID, channel.Id, permission)
}

// TeamOptions lists the teams the user may choose in the dashboard.
func TeamOptions(api plugin.API, userID string) (teams []map[string]any, systemAdmin bool, err *model.AppError) {
	systemAdmin = api.HasPermissionTo(userID, model.PermissionManageSystem)
	var all []*model.Team
	if systemAdmin {
		all, err = api.GetTeams()
	} else {
		all, err = api.GetTeamsForUser(userID)
	}
	if err != nil {
		return nil, systemAdmin, Error(http.StatusInternalServerError, "Could not load your teams.")
	}
	teams = []map[string]any{}
	for _, team := range all {
		if team.DeleteAt == 0 {
			teams = append(teams, map[string]any{"id": team.Id, "name": team.DisplayName, "can_manage": api.HasPermissionToTeam(userID, team.Id, model.PermissionManageTeam)})
		}
	}
	return teams, systemAdmin, nil
}

// AddMissingMembers appends an add_member change for every active team member
// who is absent from the channels. skipUserID, if set, is never added.
func AddMissingMembers(ctx context.Context, api plugin.API, preview *Preview, teamID string, channels []*model.Channel, skipUserID string) *model.AppError {
	for page := 0; ; page++ {
		if ctx.Err() != nil {
			return Error(http.StatusRequestTimeout, "Preview cancelled. Nothing was changed.")
		}
		users, err := api.GetUsersInTeam(teamID, page, 100)
		if err != nil {
			return Error(http.StatusInternalServerError, "Could not list team members.")
		}
		for _, user := range users {
			if user.DeleteAt != 0 || (skipUserID != "" && user.Id == skipUserID) {
				continue
			}
			for _, channel := range channels {
				_, err := api.GetChannelMember(channel.Id, user.Id)
				if err != nil && err.StatusCode != http.StatusNotFound {
					return Error(http.StatusInternalServerError, "Could not check channel membership. Nothing was changed.")
				}
				if err != nil {
					preview.Changes = append(preview.Changes, Change{Kind: "add_member", UserID: user.Id, Username: user.Username, ChannelID: channel.Id, Channel: channel.DisplayName, Before: "Not a member", After: "Channel member"})
				}
			}
		}
		if len(preview.Changes) > MaxChanges {
			return Error(http.StatusBadRequest, "This preview exceeds 10,000 changes. Narrow the scope before retrying.")
		}
		if len(users) < 100 {
			return nil
		}
	}
}
