package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/kvutil"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/default-channels/server/sidebar"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

const adminPreviewPrefix = dashboard.PreviewPrefix

type adminInput = dashboard.Input
type adminChange = dashboard.Change
type adminPreview = dashboard.Preview
type adminPlan = dashboard.Plan

func (p *Plugin) serveAdminDashboard(w http.ResponseWriter, r *http.Request) {
	h := dashboard.Handler{
		API: p.API, Actions: []string{"categories", "default_set", "default_unset", defaultBackfillAction},
		Options: p.adminOptions, Build: p.buildAdminPreview, Apply: p.applyAdminPreview,
		Report: func(message string) { p.reportError("Dashboard operation failed", "detail", message) },
		Audit:  p.audit,
		Status: p.dashboardStatus,
		Available: func(action string) bool {
			config := p.getConfiguration()
			switch action {
			case "categories":
				return config.CategoriesEnabled
			case "default_set", "default_unset", defaultBackfillAction:
				return config.DefaultChannels_OnOffBool
			default:
				return false
			}
		},
		Lock: func(ctx context.Context, input dashboard.Input) (func(), *model.AppError) {
			if input.Action != "default_set" && input.Action != "default_unset" {
				return nil, nil
			}
			lock, err := cluster.NewMutex(p.API, "default_channels")
			if err != nil {
				return nil, dashboard.Error(http.StatusInternalServerError, "Could not lock default channels.")
			}
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if err := lock.LockWithContext(ctx); err != nil {
				return nil, dashboard.Error(http.StatusServiceUnavailable, "Default channels are busy. Please try again.")
			}
			return lock.Unlock, nil
		},
	}
	h.ServeHTTP(w, r)
}

func (p *Plugin) adminChannels(ctx context.Context, userID, teamID string) ([]*model.Channel, error) {
	if !p.API.HasPermissionToTeam(userID, teamID, model.PermissionManageTeam) {
		channels, err := p.API.GetChannelsForTeamForUser(teamID, userID, false)
		if err != nil {
			return nil, err
		}
		return channels, nil
	}
	rest := &categoryREST{plugin: p}
	defer rest.close()
	if err := rest.ensureSession(); err != nil {
		return nil, err
	}
	var channels []*model.Channel
	for page, size := 0, 100; ; page++ {
		result, _, err := rest.client.SearchAllChannelsPaged(ctx, &model.ChannelSearch{TeamIds: []string{teamID}, Public: true, Private: true, Page: &page, PerPage: &size})
		if err != nil {
			return nil, err
		}
		for _, channel := range result.Channels {
			channels = append(channels, &channel.Channel)
		}
		if len(result.Channels) < size {
			return channels, nil
		}
	}
}

func (p *Plugin) adminOptions(ctx context.Context, userID, teamID string) (map[string]any, *model.AppError) {
	teamOptions, systemAdmin, err := dashboard.TeamOptions(p.API, userID)
	if err != nil {
		return nil, err
	}
	allowed := false
	for _, team := range teamOptions {
		allowed = allowed || team["id"] == teamID
	}
	channelOptions := []map[string]any{}
	if teamID != "" {
		if !allowed {
			return nil, dashboard.Error(http.StatusForbidden, "You do not have access to this team.")
		}
		channels, chErr := p.adminChannels(ctx, userID, teamID)
		if chErr != nil {
			return nil, dashboard.Error(http.StatusInternalServerError, "Could not load this team's channels.")
		}
		config := p.getConfiguration()
		for _, channel := range channels {
			if eligibleDefaultChannel(channel, teamID) {
				channelOptions = append(channelOptions, map[string]any{
					"id": channel.Id, "name": channel.DisplayName, "private": channel.Type == model.ChannelTypePrivate,
					"category":   channel.DefaultCategoryName,
					"is_default": slices.Contains(config.defaultChannelIDs(), channel.Id), "built_in": channel.Name == model.DefaultChannelName,
				})
			}
		}
	}
	return map[string]any{"system_admin": systemAdmin, "teams": teamOptions, "channels": channelOptions}, nil
}

func (p *Plugin) buildAdminPreview(ctx context.Context, userID string, input adminInput) (*adminPreview, *model.AppError) {
	preview := &adminPreview{Changes: []adminChange{}, Warnings: []string{}}
	if !slices.Contains([]string{"categories", "default_set", "default_unset", defaultBackfillAction}, input.Action) {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose an implemented dashboard action.")
	}
	if input.TeamID == "" {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose a team.")
	}
	if !p.API.HasPermissionToTeam(userID, input.TeamID, model.PermissionManageTeam) {
		return nil, dashboard.Error(http.StatusForbidden, "Only team admins can run this action.")
	}
	team, err := p.API.GetTeam(input.TeamID)
	if err != nil || team == nil || team.DeleteAt != 0 {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose an active team.")
	}
	var config configuration
	data, _ := json.Marshal(p.API.GetPluginConfig())
	if json.Unmarshal(data, &config) != nil {
		return nil, dashboard.Error(http.StatusInternalServerError, "Could not load plugin settings.")
	}
	if input.Action == "categories" {
		return p.adminCategoryPreview(ctx, userID, input, team.DisplayName)
	}
	if input.Action == defaultBackfillAction {
		return p.buildDefaultBackfillPreview(ctx, team, &config)
	}
	channel, chErr := p.API.GetChannel(input.ChannelID)
	if chErr != nil || channel == nil || !eligibleDefaultChannel(channel, input.TeamID) {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose an active public or private channel in this team.")
	}
	if !config.DefaultChannels_OnOffBool || channel.Name == model.DefaultChannelName {
		return nil, dashboard.Error(http.StatusBadRequest, "Enable Default Channels first. Town Square is built in and cannot be changed here.")
	}
	isDefault := slices.Contains(config.defaultChannelIDs(), channel.Id)
	set := input.Action == "default_set"
	preview.Summary = "Change the default-channel status of " + channel.DisplayName + "."
	if isDefault == set {
		return preview, nil
	}
	before, after := "Not a default channel", "Default channel"
	if !set {
		before, after = after, before
	}
	preview.Changes = append(preview.Changes, adminChange{Kind: "default", ChannelID: channel.Id, Channel: channel.DisplayName, Before: before, After: after})
	if !set {
		preview.Warnings = []string{"Stops automatic additions. Existing members and their sidebar placement are unchanged."}
		return preview, nil
	}
	preview.Warnings = []string{"Queues a background addition of current active team members, including guests and bots. Future team members will join automatically. Sidebar categories are unchanged."}
	if err := dashboard.AddMissingMembers(ctx, p.API, preview, input.TeamID, []*model.Channel{channel}, nil); err != nil {
		return nil, err
	}
	dashboard.SortChanges(preview)
	return preview, nil
}

func (p *Plugin) adminCategoryPreview(ctx context.Context, userID string, input adminInput, teamName string) (*adminPreview, *model.AppError) {
	channels, err := p.adminChannels(ctx, userID, input.TeamID)
	if err != nil {
		return nil, dashboard.Error(http.StatusInternalServerError, "Could not list channels for category synchronization.")
	}
	preview := &adminPreview{Summary: "Sync default categories for " + teamName + ".", Changes: []adminChange{}, Warnings: []string{
		"Overrides personal sidebar placement, including Favorites. Missing destination categories are created; affected custom categories with no active channels may be deleted.",
		"Only reviewed member/channel pairs are queued. A later default-category change cancels that channel's queued work. Archived channels are skipped.",
	}}
	for _, channel := range channels {
		if !eligibleDefaultChannel(channel, input.TeamID) || channel.DefaultCategoryName == "" || (input.ChannelID != "" && input.ChannelID != channel.Id) {
			continue
		}
		for page := 0; ; page++ {
			if ctx.Err() != nil {
				return nil, dashboard.Error(http.StatusRequestTimeout, "Preview cancelled. Nothing was changed.")
			}
			members, err := p.API.GetChannelMembers(channel.Id, page, 100)
			if err != nil {
				return nil, dashboard.Error(http.StatusInternalServerError, "Could not list channel members.")
			}
			for _, member := range members {
				categories, err := p.API.GetChannelSidebarCategories(member.UserId, input.TeamID)
				if err != nil || categories == nil {
					return nil, dashboard.Error(http.StatusInternalServerError, "Could not inspect member sidebar categories.")
				}
				var before []string
				correct := false
				for _, category := range categories.Categories {
					if category != nil && slices.Contains(category.Channels, channel.Id) {
						before = append(before, category.DisplayName)
						correct = sidebar.Matches(category, channel.DefaultCategoryName)
					}
				}
				if correct && len(before) == 1 {
					continue
				}
				user, err := p.API.GetUser(member.UserId)
				if err != nil || user == nil {
					return nil, dashboard.Error(http.StatusInternalServerError, "Could not load a channel member.")
				}
				slices.Sort(before)
				from := strings.Join(before, ", ")
				if from == "" {
					from = "Uncategorized"
				}
				preview.Changes = append(preview.Changes, adminChange{Kind: "category", UserID: member.UserId, Username: user.Username, ChannelID: channel.Id, Channel: channel.DisplayName, Before: from, After: channel.DefaultCategoryName})
			}
			if len(preview.Changes) > dashboard.MaxChanges {
				return nil, dashboard.Error(http.StatusBadRequest, "This preview exceeds 10,000 changes. Choose a single channel.")
			}
			if len(members) < 100 {
				break
			}
		}
	}
	dashboard.SortChanges(preview)
	return preview, nil
}

func (p *Plugin) applyAdminPreview(ctx context.Context, userID string, input adminInput, password string, preview *adminPreview) map[string]any {
	completed, failed, queued := 0, 0, 0
	message := "Reviewed changes applied."
	if len(preview.Changes) == 0 {
		return map[string]any{"completed": 0, "failed": 0, "queued": 0, "message": "Nothing to change."}
	}
	if input.Action == defaultBackfillAction {
		return p.applyDefaultBackfill(ctx, input, preview)
	}
	if input.Action == "default_set" || input.Action == "default_unset" {
		if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) {
			return map[string]any{"completed": 0, "failed": len(preview.Changes), "queued": 0, "message": "Changes stopped because the dashboard or feature was disabled."}
		}
		settings := maps.Clone(p.API.GetPluginConfig())
		data, _ := json.Marshal(settings)
		var config configuration
		if json.Unmarshal(data, &config) != nil {
			return map[string]any{"completed": 0, "failed": 1, "queued": 0, "message": "Could not read plugin settings. Generate a new preview."}
		}
		response, err := p.setDefaultChannel(&model.CommandArgs{TeamId: input.TeamID, ChannelId: input.ChannelID}, input.Action == "default_set", settings, &config)
		if err != nil {
			return map[string]any{"completed": 0, "failed": 1, "queued": 0, "message": "Could not save the default channel. Generate a new preview to check the current state."}
		}
		return map[string]any{"completed": 1, "failed": 0, "queued": len(preview.Changes) - 1, "message": response.Text}
	}
	if input.Action == "categories" {
		jobs := map[string]*categoryJob{}
		for _, change := range preview.Changes {
			if jobs[change.ChannelID] == nil {
				jobs[change.ChannelID] = &categoryJob{TeamID: input.TeamID, ChannelID: change.ChannelID, NewName: change.After, Confirmed: true, Scanned: true, FixedScope: true, CreatedAt: time.Now().UnixMilli(), Pending: map[string][]string{}}
			}
			jobs[change.ChannelID].Pending[change.UserID] = nil
		}
		for _, job := range jobs {
			config := p.getConfiguration()
			if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) || !config.CategoriesEnabled {
				failed += len(job.Pending)
				continue
			}
			if err := p.saveCategoryJob(categoryJobPrefix+model.NewId(), job); err != nil {
				p.reportError("Could not queue dashboard category synchronization", "channel_id", job.ChannelID, "error", err)
				failed += len(job.Pending)
			} else {
				queued += len(job.Pending)
			}
		}
		message = "Reviewed category moves queued in the background. Later default-category changes cancel queued work for that channel."
	}
	if failed > 0 {
		message += " Some changes failed. Review a fresh preview before retrying."
	}
	return map[string]any{"completed": completed, "failed": failed, "queued": queued, "message": message}
}

const defaultBackfillAction = "default_backfill"

// teamDefaultChannels returns the configured default channels that are active in the team.
func (p *Plugin) teamDefaultChannels(config *configuration, teamID string) ([]*model.Channel, *model.AppError) {
	var channels []*model.Channel
	for _, id := range config.defaultChannelIDs() {
		channel, err := p.API.GetChannel(id)
		if err != nil && err.StatusCode != http.StatusNotFound {
			return nil, dashboard.Error(http.StatusInternalServerError, "Could not load a configured default channel. Nothing was changed.")
		}
		if err == nil && channel != nil && eligibleDefaultChannel(channel, teamID) {
			channels = append(channels, channel)
		}
	}
	return channels, nil
}

func (p *Plugin) buildDefaultBackfillPreview(ctx context.Context, team *model.Team, config *configuration) (*adminPreview, *model.AppError) {
	if !config.DefaultChannels_OnOffBool {
		return nil, dashboard.Error(http.StatusBadRequest, "Enable Default Channels first.")
	}
	channels, err := p.teamDefaultChannels(config, team.Id)
	if err != nil {
		return nil, err
	}
	if len(channels) == 0 {
		return nil, dashboard.Error(http.StatusBadRequest, "This team has no configured default channels.")
	}
	preview := &adminPreview{
		Summary: "Add active members of " + team.DisplayName + " to its default channels.",
		Changes: []adminChange{},
		Warnings: []string{
			"Members who previously left a default channel will be re-added.",
			"Includes guests and bots. Additions run in the background; sidebar categories are unchanged.",
		},
	}
	if err := dashboard.AddMissingMembers(ctx, p.API, preview, team.Id, channels, nil); err != nil {
		return nil, err
	}
	dashboard.SortChanges(preview)
	return preview, nil
}

// applyDefaultBackfill queues the reviewed member/channel pairs for the
// default channel worker, which rechecks the settings and memberships.
func (p *Plugin) applyDefaultBackfill(ctx context.Context, input adminInput, preview *adminPreview) map[string]any {
	if len(preview.Changes) == 0 {
		return map[string]any{"completed": 0, "failed": 0, "queued": 0, "message": "Nothing to change."}
	}
	pending := map[string][]string{}
	var channelIDs []string
	for _, change := range preview.Changes {
		if pending[change.ChannelID] == nil {
			channelIDs = append(channelIDs, change.ChannelID)
		}
		pending[change.ChannelID] = append(pending[change.ChannelID], change.UserID)
	}
	queued, failed := 0, 0
	for _, channelID := range channelIDs {
		users := pending[channelID]
		if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) || !p.getConfiguration().DefaultChannels_OnOffBool {
			failed += len(users)
			continue
		}
		job := &defaultChannelJob{TeamID: input.TeamID, ChannelID: channelID, Scanned: true, Pending: users}
		if err := p.saveDefaultChannelJob(defaultChannelJobPrefix+model.NewId(), job); err != nil {
			p.reportError("Could not queue dashboard default channel backfill", "team_id", input.TeamID, "channel_id", channelID, "error", err)
			failed += len(users)
		} else {
			queued += len(users)
		}
	}
	message := "Reviewed additions queued in the background."
	if failed > 0 {
		message += " Some additions were not queued. Review a fresh preview before retrying."
	}
	return map[string]any{"completed": 0, "failed": failed, "queued": queued, "message": message}
}

func queueStatus(label string, count int, enabled bool) dashboard.StatusItem {
	switch {
	case count == 0:
		return dashboard.StatusItem{Label: label, Value: "None", Level: dashboard.LevelOK}
	case !enabled:
		return dashboard.StatusItem{Label: label, Value: fmt.Sprintf("%d paused", count), Level: dashboard.LevelWarning, Detail: "Queued work resumes when the feature is enabled."}
	default:
		return dashboard.StatusItem{Label: label, Value: fmt.Sprintf("%d queued", count), Level: dashboard.LevelInfo}
	}
}

func (p *Plugin) dashboardStatus(context.Context) []dashboard.StatusItem {
	config := p.getConfiguration()
	items := []dashboard.StatusItem{
		p.configState.StatusItem(),
		dashboard.Channel("Error reporting channel", config.ErrorChannelID),
		dashboard.Channel("Audit channel", config.AuditChannelID),
		dashboard.Feature("Default categories", config.CategoriesEnabled),
		dashboard.Feature("Team join categories", config.TeamJoinCategories_OnOffBool),
		dashboard.Feature("Default channels", config.DefaultChannels_OnOffBool),
	}
	teams, unavailable, lookupFailed := map[string]bool{}, 0, false
	for _, id := range config.defaultChannelIDs() {
		channel, err := p.API.GetChannel(id)
		switch {
		case err != nil && err.StatusCode != http.StatusNotFound:
			lookupFailed = true
		case err != nil || channel == nil || channel.DeleteAt != 0:
			unavailable++
		default:
			teams[channel.TeamId] = true
		}
	}
	teamsItem := dashboard.StatusItem{Label: "Teams with default channels", Value: fmt.Sprint(len(teams)), Level: dashboard.LevelInfo}
	switch {
	case lookupFailed:
		teamsItem.Level, teamsItem.Detail = dashboard.LevelWarning, "Some configured default channels could not be loaded."
	case unavailable > 0:
		teamsItem.Level, teamsItem.Detail = dashboard.LevelWarning, fmt.Sprintf("%d configured default channels are archived or missing.", unavailable)
	}
	items = append(items, teamsItem)
	for _, queue := range []struct {
		label, prefix string
		enabled       bool
	}{
		{"Queued default channel additions", defaultChannelJobPrefix, config.DefaultChannels_OnOffBool},
		{"Queued Town Square default removals", townSquarePrunePrefix, true},
		{"Queued category synchronizations", categoryJobPrefix, config.CategoriesEnabled},
	} {
		keys, err := kvutil.ListKeys(p.API, queue.prefix, 100)
		if err != nil {
			items = append(items, dashboard.StatusItem{Label: queue.label, Value: "Unknown", Level: dashboard.LevelWarning, Detail: "Could not read the queue."})
			continue
		}
		items = append(items, queueStatus(queue.label, len(keys), queue.enabled))
	}
	settingsItem := dashboard.StatusItem{Label: "Queued channel setting updates", Value: "Unknown", Level: dashboard.LevelWarning, Detail: "Could not read the queue."}
	if data, err := p.API.KVGet(defaultChannelSettingsKey); err == nil {
		var state defaultChannelSettingsState
		if len(data) == 0 || json.Unmarshal(data, &state) == nil {
			settingsItem = queueStatus(settingsItem.Label, len(state.Pending), config.DefaultChannels_OnOffBool)
		}
	}
	return append(items, settingsItem)
}
