// Package onboarding contains shared team onboarding operations.
package onboarding

import (
	"fmt"
	"net/http"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mattermostutil"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

func GetTeams(api plugin.API, teamIDs []string) ([]*model.Team, error) {
	teams := make([]*model.Team, 0, len(teamIDs))
	for _, teamID := range teamIDs {
		team, err := api.GetTeam(teamID)
		if err != nil {
			return nil, fmt.Errorf("get configured default team %q: %w", teamID, err)
		}
		if team == nil {
			return nil, fmt.Errorf("get configured default team %q returned no team", teamID)
		}
		teams = append(teams, team)
	}
	return teams, nil
}

// AddUserToTeams adds the user to each team, stopping once stillEnabled reports
// false. A nil stillEnabled never stops early.
func AddUserToTeams(api plugin.API, userID string, teams []*model.Team, stillEnabled func() bool) error {
	enabled := func() bool { return stillEnabled == nil || stillEnabled() }
	var firstErr error
	for _, team := range teams {
		if !enabled() {
			return mattermostutil.FirstError(firstErr, fmt.Errorf("onboarding is disabled"))
		}
		if team == nil {
			firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("configured team lookup returned no team"))
			continue
		}
		if _, err := api.GetTeamMember(team.Id, userID); err != nil {
			if err.StatusCode != http.StatusNotFound {
				firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("check membership in team %q: %w", team.Name, err))
				continue
			}
			if !enabled() {
				return mattermostutil.FirstError(firstErr, fmt.Errorf("onboarding is disabled"))
			}
			if _, err := api.CreateTeamMember(team.Id, userID); err != nil {
				firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("add user to team %q: %w", team.Name, err))
			}
		}
	}
	return firstErr
}
