package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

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
		API: p.API, Actions: []string{"mass_add", postSearchAction, townSquareSwitchAction, teamRenameAction, reactionBackfillAction},
		Options: p.adminOptions, Build: p.buildAdminPreview, Apply: p.applyAdminPreview,
		Lock: func(context.Context, dashboard.Input) (func(), *model.AppError) {
			p.adminActionLock.Lock()
			return p.adminActionLock.Unlock, nil
		},
		Report: func(message string) { p.reportError("Dashboard operation failed", "detail", message) },
		Audit:  p.audit,
		Status: p.dashboardStatus,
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
			case reactionBackfillAction:
				return config.ReactionChannelsEnabled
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
	return map[string]any{"system_admin": systemAdmin, "teams": teamOptions, "channels": channelOptions, "reaction_rules": p.reactionRuleOptions()}, nil
}

func (p *Plugin) buildAdminPreview(ctx context.Context, userID string, input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	switch input.Action {
	case townSquareSwitchAction:
		return p.buildTownSquarePreview(ctx, input)
	case teamRenameAction:
		return p.buildTeamRenamePreview(input)
	case reactionBackfillAction:
		return p.buildReactionBackfillPreview(ctx, input)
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
	case reactionBackfillAction:
		return p.applyReactionBackfill(ctx, input, preview)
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

const reactionBackfillAction = "reaction_backfill"

// maxReactionBackfillWarnings bounds the skipped-user warnings in one preview.
const maxReactionBackfillWarnings = 20

// reactionRuleOptions describes the configured reaction channel entries
// without post contents.
func (p *Plugin) reactionRuleOptions() []map[string]any {
	config := p.getConfiguration()
	options := []map[string]any{}
	if !config.ReactionChannelsEnabled || len(config.ReactionChannels) == 0 {
		return options
	}
	options = append(options, map[string]any{"value": "all", "label": "All entries"})
	names := map[string]string{}
	for i, rule := range config.ReactionChannels {
		channels := make([]string, 0, len(rule.ChannelIDs))
		for _, channelID := range rule.ChannelIDs {
			if _, ok := names[channelID]; !ok {
				names[channelID] = channelID
				if channel, err := p.API.GetChannel(channelID); err == nil && channel != nil {
					names[channelID] = channel.DisplayName
				}
			}
			channels = append(channels, names[channelID])
		}
		emojis := make([]string, len(rule.Emojis))
		for j, name := range rule.Emojis {
			emojis[j] = ":" + name + ":"
		}
		options = append(options, map[string]any{
			"value": strconv.Itoa(i + 1),
			"label": fmt.Sprintf("Entry %d: post %s, %s → %s", i+1, rule.PostID, strings.Join(emojis, " "), strings.Join(channels, ", ")),
		})
	}
	return options
}

// selectedReactionRules returns the zero-based entries chosen by the rule parameter.
func selectedReactionRules(config *configuration, value string) ([]int, *model.AppError) {
	if len(config.ReactionChannels) == 0 {
		return nil, dashboard.Error(http.StatusBadRequest, "Configure a reaction channel entry first.")
	}
	if value == "all" {
		indices := make([]int, len(config.ReactionChannels))
		for i := range indices {
			indices[i] = i
		}
		return indices, nil
	}
	index, err := strconv.Atoi(value)
	if err != nil || index < 1 || index > len(config.ReactionChannels) || strconv.Itoa(index) != value {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose a configured reaction channel entry or all entries.")
	}
	return []int{index - 1}, nil
}

func (p *Plugin) buildReactionBackfillPreview(ctx context.Context, input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	config := p.getConfiguration()
	indices, appErr := selectedReactionRules(config, input.Param("rule"))
	if appErr != nil {
		return nil, appErr
	}
	scope := "all reaction channel entries"
	if len(indices) == 1 && input.Param("rule") != "all" {
		scope = fmt.Sprintf("reaction channel entry %d", indices[0]+1)
	}
	preview := &dashboard.Preview{
		Summary:  "Add users who reacted with a configured emoji for " + scope + " to the entry's channels.",
		Changes:  []dashboard.Change{},
		Warnings: []string{"Deactivated users and bots are skipped. Nobody is removed."},
	}
	cancelled := func() *model.AppError {
		return dashboard.Error(http.StatusRequestTimeout, "Preview cancelled. Nothing was changed.")
	}
	channels := map[string]*model.Channel{}
	users := map[string]*model.User{}
	seen := map[string]bool{}
	skipped := 0
	for _, i := range indices {
		rule := config.ReactionChannels[i]
		reactions, err := p.API.GetReactions(rule.PostID)
		if err != nil {
			return nil, dashboard.Error(http.StatusInternalServerError, fmt.Sprintf("Could not load reactions for reaction channel entry %d.", i+1))
		}
		var reactors []string
		for _, reaction := range reactions {
			if reaction != nil && reaction.DeleteAt == 0 && slices.Contains(rule.Emojis, reaction.EmojiName) && !slices.Contains(reactors, reaction.UserId) {
				reactors = append(reactors, reaction.UserId)
			}
		}
		slices.Sort(reactors)
		for _, channelID := range rule.ChannelIDs {
			channel, known := channels[channelID]
			if !known {
				loaded, err := p.API.GetChannel(channelID)
				if err != nil && err.StatusCode != http.StatusNotFound {
					return nil, dashboard.Error(http.StatusInternalServerError, fmt.Sprintf("Could not load a channel of reaction channel entry %d.", i+1))
				}
				if err != nil || loaded == nil || loaded.DeleteAt != 0 {
					preview.Warnings = append(preview.Warnings, fmt.Sprintf("Entry %d: channel %s is missing or archived and is skipped.", i+1, channelID))
					loaded = nil
				}
				channels[channelID], channel = loaded, loaded
			}
			if channel == nil {
				continue
			}
			for _, userID := range reactors {
				if ctx.Err() != nil {
					return nil, cancelled()
				}
				if seen[channelID+":"+userID] {
					continue
				}
				seen[channelID+":"+userID] = true
				user, known := users[userID]
				if !known {
					loaded, err := p.API.GetUser(userID)
					if err != nil && err.StatusCode != http.StatusNotFound {
						return nil, dashboard.Error(http.StatusInternalServerError, "Could not load a reacting user. Nothing was changed.")
					}
					if err != nil || loaded == nil || loaded.DeleteAt != 0 || loaded.IsBot {
						loaded = nil
					}
					users[userID], user = loaded, loaded
				}
				if user == nil {
					continue
				}
				_, err := p.API.GetChannelMember(channelID, userID)
				if err == nil {
					continue
				}
				if err.StatusCode != http.StatusNotFound {
					return nil, dashboard.Error(http.StatusInternalServerError, "Could not check channel membership. Nothing was changed.")
				}
				member, err := p.API.GetTeamMember(channel.TeamId, userID)
				if err != nil && err.StatusCode != http.StatusNotFound {
					return nil, dashboard.Error(http.StatusInternalServerError, "Could not check team membership. Nothing was changed.")
				}
				if err != nil || member == nil || member.DeleteAt != 0 {
					if skipped < maxReactionBackfillWarnings {
						preview.Warnings = append(preview.Warnings, fmt.Sprintf("@%s is not a member of the team of %s and is skipped.", user.Username, channel.DisplayName))
					}
					skipped++
					continue
				}
				if len(preview.Changes) == dashboard.MaxChanges {
					return nil, dashboard.Error(http.StatusBadRequest, "This preview exceeds 10,000 changes. Choose a single entry.")
				}
				preview.Changes = append(preview.Changes, dashboard.Change{Kind: "add_member", UserID: userID, Username: user.Username, ChannelID: channelID, Channel: channel.DisplayName, Before: "Reacted, not a member", After: "Channel member"})
			}
		}
	}
	if skipped > maxReactionBackfillWarnings {
		preview.Warnings = append(preview.Warnings, fmt.Sprintf("%d more reacting users are not members of the channel's team and are skipped.", skipped-maxReactionBackfillWarnings))
	}
	dashboard.SortChanges(preview)
	return preview, nil
}

func (p *Plugin) applyReactionBackfill(ctx context.Context, input dashboard.Input, preview *dashboard.Preview) map[string]any {
	if len(preview.Changes) == 0 {
		return map[string]any{"completed": 0, "failed": 0, "queued": 0, "message": "Nothing to change."}
	}
	config := p.getConfiguration()
	indices, _ := selectedReactionRules(config, input.Param("rule"))
	completed, failed := 0, 0
	for n, change := range preview.Changes {
		if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) {
			failed += len(preview.Changes) - n
			break
		}
		entry, postID := 0, ""
		for _, i := range indices {
			if slices.Contains(config.ReactionChannels[i].ChannelIDs, change.ChannelID) {
				entry, postID = i+1, config.ReactionChannels[i].PostID
				break
			}
		}
		if p.joinReactionChannel(entry, postID, change.ChannelID, change.UserID) == reactionJoinFailed {
			failed++
		} else {
			completed++
		}
	}
	message := "Reviewed changes applied."
	if failed > 0 {
		message += " Some changes failed or were not attempted. Review a fresh preview before retrying."
	}
	return map[string]any{"completed": completed, "failed": failed, "queued": 0, "message": message}
}

func (p *Plugin) dashboardStatus(context.Context) []dashboard.StatusItem {
	config := p.getConfiguration()
	audit := dashboard.StatusItem{Label: "Audit level", Value: "None", Level: dashboard.LevelOff}
	if config.AuditLevel == "all" {
		audit = dashboard.StatusItem{Label: "Audit level", Value: "All supported events", Level: dashboard.LevelOK}
	}
	rules := dashboard.StatusItem{Label: "Reaction channel entries", Value: strconv.Itoa(len(config.ReactionChannels)), Level: dashboard.LevelInfo}
	if config.ReactionChannelsEnabled && len(config.ReactionChannels) == 0 {
		rules.Level, rules.Detail = dashboard.LevelWarning, "Reaction channels are enabled without any entries."
	}
	return []dashboard.StatusItem{
		p.configState.StatusItem(),
		dashboard.Channel("Error reporting channel", config.ErrorChannelID),
		dashboard.Channel("Audit channel", config.AuditChannelID),
		audit,
		dashboard.Feature("Text emoji conversion", config.ConvertToTextEmojies),
		dashboard.Feature("Moderator bot", config.ModeratorBot_OnOffBool),
		dashboard.Feature("@reactions mentions", config.Reactions_OnOffBool),
		dashboard.Feature("Reaction channels", config.ReactionChannelsEnabled),
		rules,
		dashboard.Feature("Profile popover wrap fix", config.ProfilePopoverWrapEnabled),
		dashboard.Feature("Admin console layout fix", config.AdminConsoleLayoutFixEnabled),
		dashboard.Feature("Onboarding", config.OnboardingEnabled),
		dashboard.Feature("Team and member commands", config.TeamCommandsEnabled),
		dashboard.Feature("Team leave cleanup", config.TeamLeaveCleanupEnabled),
		dashboard.Feature("Mass add", config.MassAddEnabled),
		dashboard.Feature("Regex post search", config.PostSearchEnabled),
		dashboard.Feature("Town Square switch", config.TownSquareSwitchEnabled),
		dashboard.Feature("Team URL rename", config.TeamRenameEnabled),
	}
}
