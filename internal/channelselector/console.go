package channelselector

import (
	"encoding/json"
	"net/http"

	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Feature) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	userID := r.Header.Get("Mattermost-User-Id")
	if userID == "" {
		fail(http.StatusUnauthorized, "Sign in to view "+p.definition.Name+" channels.")
		return
	}
	if !p.api.HasPermissionTo(userID, model.PermissionManageSystem) {
		fail(http.StatusForbidden, "Only system admins can view "+p.definition.Name+" channels across teams.")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		fail(http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	config := p.getConfiguration()
	channels, err := p.channelsForConsole(config.IncludeTownSquare)
	if err != nil {
		fail(http.StatusInternalServerError, "Could not load "+p.definition.Name+" channels. Refresh to try again.")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"channels": channels, "enabled": config.Enabled})
}

func (p *Feature) channelsForConsole(includeTownSquare bool) ([]*model.ChannelWithTeamData, error) {
	channels := []*model.ChannelWithTeamData{}
	teams, appErr := p.api.GetTeamsForUser(p.botID)
	if appErr != nil {
		p.reportError("Could not load "+p.definition.Name+" channel teams", "error", appErr)
		return nil, appErr
	}
	for _, team := range teams {
		teamChannels, err := p.api.GetChannelsForTeamForUser(team.Id, p.botID, false)
		if err != nil {
			p.reportError("Could not load "+p.definition.Name+" team channels", "team_id", team.Id, "error", err)
			return nil, err
		}
		adminChannels := make(map[string]bool)
		for page := 0; ; page++ {
			members, err := p.api.GetChannelMembersForUser(team.Id, p.botID, page, pageSize)
			if err != nil {
				p.reportError("Could not load "+p.definition.Name+" bot channel roles", "team_id", team.Id, "error", err)
				return nil, err
			}
			for _, member := range members {
				if member.SchemeAdmin {
					adminChannels[member.ChannelId] = true
				}
			}
			if len(members) < pageSize {
				break
			}
		}
		for _, channel := range teamChannels {
			if !adminChannels[channel.Id] || channel.DeleteAt != 0 ||
				(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) ||
				(!includeTownSquare && channel.Name == model.DefaultChannelName) {
				continue
			}
			channels = append(channels, &model.ChannelWithTeamData{
				Channel: *channel, TeamDisplayName: team.DisplayName, TeamName: team.Name,
			})
		}
	}
	return channels, nil
}
