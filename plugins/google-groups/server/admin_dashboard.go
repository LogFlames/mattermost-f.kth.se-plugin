package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/groupapi"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/scheduledmembership"
	"github.com/mattermost/mattermost/server/public/model"
)

const (
	teamRemovalDashboardAction = "google_team_removal"
	groupAddDashboardAction    = "google_group_add"
	// dashboardListLimit bounds the names listed in one preview warning.
	dashboardListLimit = 50
)

// adminDashboardRequest carries state from Build to Apply. The handler runs
// Build immediately before Apply in the same execute request, under Lock.
type adminDashboardRequest struct {
	auditLevel  string
	teamRemoval *preparedTeamRemoval
	team        *model.Team
	channel     *model.Channel
	groupEmail  string
}

func (p *Plugin) serveAdminDashboard(w http.ResponseWriter, r *http.Request) {
	request := &adminDashboardRequest{auditLevel: auditLarge}
	dashboard.Handler{
		API: p.API, Actions: []string{teamRemovalDashboardAction, groupAddDashboardAction},
		Options: p.adminOptions,
		Build: func(ctx context.Context, userID string, input dashboard.Input) (*dashboard.Preview, *model.AppError) {
			return p.buildAdminPreview(ctx, userID, input, request)
		},
		Apply: func(ctx context.Context, userID string, input dashboard.Input, _ string, preview *dashboard.Preview) map[string]any {
			return p.applyAdminPreview(ctx, userID, input, preview, request)
		},
		Lock: func(ctx context.Context, _ dashboard.Input) (func(), *model.AppError) {
			p.adminActionLock.Lock()
			unlock, err := p.lockGoogleGroupOperations(ctx)
			if err != nil {
				p.adminActionLock.Unlock()
				p.API.LogWarn("Could not lock Google Group operations for a dashboard action", "error", err.Error())
				return nil, dashboard.Error(http.StatusConflict, "Google Group operations are busy. Nothing was changed; try again.")
			}
			return func() {
				unlock()
				p.adminActionLock.Unlock()
			}, nil
		},
		Report: func(message string) { p.reportError("Dashboard operation failed", "detail", message) },
		Audit:  func(message string) { p.auditAt(request.auditLevel, message) },
		Status: p.dashboardStatus,
		Available: func(action string) bool {
			// The slash commands for both actions use the team and channel operations switch.
			return p.getConfiguration().ChannelSyncEnabled &&
				(action == teamRemovalDashboardAction || action == groupAddDashboardAction)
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
			if channel.TeamId != teamID || channel.DeleteAt != 0 ||
				(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
				continue
			}
			channelOptions = append(channelOptions, map[string]any{
				"id": channel.Id, "name": channel.DisplayName, "url_name": channel.Name, "private": channel.Type == model.ChannelTypePrivate,
				"can_add": p.googleGroupChannelMemberPermissionMessage(userID, channel) == "",
			})
		}
		sort.SliceStable(channelOptions, func(i, j int) bool {
			return strings.ToLower(channelOptions[i]["name"].(string)) < strings.ToLower(channelOptions[j]["name"].(string))
		})
	}
	return map[string]any{"system_admin": systemAdmin, "teams": teamOptions, "channels": channelOptions}, nil
}

func (p *Plugin) buildAdminPreview(_ context.Context, userID string, input dashboard.Input, request *adminDashboardRequest) (*dashboard.Preview, *model.AppError) {
	if input.TeamID == "" {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose a team.")
	}
	team, appErr := p.API.GetTeam(input.TeamID)
	if appErr != nil || team == nil || team.DeleteAt != 0 {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose an active team.")
	}
	switch input.Action {
	case teamRemovalDashboardAction:
		return p.buildTeamRemovalPreview(userID, team, input, request)
	case groupAddDashboardAction:
		return p.buildGroupAddPreview(userID, team, input, request)
	}
	return nil, dashboard.Error(http.StatusBadRequest, "Choose an implemented dashboard action.")
}

func (p *Plugin) buildTeamRemovalPreview(userID string, team *model.Team, input dashboard.Input, request *adminDashboardRequest) (*dashboard.Preview, *model.AppError) {
	targets := input.Param("targets")
	if targets == "" {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose who to remove: a Google Group, @all, or @USERNAME list.")
	}
	options, err := scheduledmembership.NewOptions(input.Param("except"), input.Param("allow_missing"), input.Param("at"), input.Param("dm"), input.Param("contact"))
	if err != nil {
		return nil, dashboard.Error(http.StatusBadRequest, err.Error())
	}
	selector, usernames, err := p.parseTeamRemovalSelector(targets)
	if err != nil {
		return nil, dashboard.Error(http.StatusBadRequest, err.Error())
	}
	if !p.isSystemAdmin(userID) {
		return nil, dashboard.Error(http.StatusForbidden, "Only system admins can manage scheduled team removals.")
	}
	if message := p.teamRemovalAccessMessage(userID, team.Id, options); message != "" {
		return nil, dashboard.Error(http.StatusBadRequest, message)
	}
	location, err := time.LoadLocation(scheduledmembership.TimeZone)
	if err != nil {
		return nil, dashboard.Error(http.StatusInternalServerError, "Could not load the Stockholm time zone.")
	}
	prepared, err := p.prepareTeamRemoval(userID, team, "", selector, usernames, options, location)
	if err != nil {
		return nil, dashboard.Error(http.StatusBadRequest, err.Error())
	}
	estimate := prepared.Estimate
	if len(estimate.RemoveUsers) > dashboard.MaxChanges {
		return nil, dashboard.Error(http.StatusBadRequest, fmt.Sprintf("More than %d members would be removed; use the slash command instead.", dashboard.MaxChanges))
	}
	request.teamRemoval, request.team = &prepared, team
	request.auditLevel = teamRemovalAuditLevel(prepared.Job)

	when, dm := teamRemovalScheduleLabels(prepared.Job, prepared.RemoveAt, location)
	after, summaryWhen := "Removed from team", "immediately after confirmation"
	if prepared.Job.Date != "" {
		after, summaryWhen = "Removed at "+when, "at "+when
	}
	preview := &dashboard.Preview{
		Summary: fmt.Sprintf("Remove %s from team %s %s.", strings.ReplaceAll(teamRemovalSelectorLabel(prepared.Job), "`", ""), team.DisplayName, summaryWhen),
		Changes: make([]dashboard.Change, 0, len(estimate.RemoveUsers)),
		Warnings: []string{
			"Exemptions: " + strings.ReplaceAll(teamRemovalExemptionLabels(prepared.Job.Exemptions), "`", ""),
			"Always kept: you, the contact user, bots, and deactivated accounts.",
			"Direct messages: " + dm + ".",
		},
	}
	for _, user := range estimate.RemoveUsers {
		preview.Changes = append(preview.Changes, dashboard.Change{Kind: "remove from team", UserID: user.Id, Username: user.Username, Before: "Team member", After: after})
	}
	for _, list := range []struct {
		label string
		names []string
	}{
		{"Kept by exemptions or as the contact", estimate.Exempt},
		{"Kept because their Google account creation time could not be found", estimate.Unknown},
		{"Skipped listed users that are not removable team members, or are you", estimate.Skipped},
		{"Exempt Google Groups that do not exist yet; the removal waits until they exist and expires if they do not exist by the removal time", estimate.MissingGroups},
	} {
		if len(list.names) > 0 {
			preview.Warnings = append(preview.Warnings, dashboardNameList(list.label, list.names))
		}
	}
	preview.Warnings = append(preview.Warnings, "Membership and exemptions are re-evaluated when the removal runs; the list shows who would be removed now.")
	dashboard.SortChanges(preview)
	return preview, nil
}

// dashboardNameList formats a bounded, sorted list for a preview warning.
func dashboardNameList(label string, names []string) string {
	names = slices.Clone(names)
	slices.Sort(names)
	text := fmt.Sprintf("%s (%d): %s", label, len(names), strings.Join(names[:min(len(names), dashboardListLimit)], ", "))
	if len(names) > dashboardListLimit {
		text += fmt.Sprintf(", and %d more", len(names)-dashboardListLimit)
	}
	return text
}

func (p *Plugin) buildGroupAddPreview(userID string, team *model.Team, input dashboard.Input, request *adminDashboardRequest) (*dashboard.Preview, *model.AppError) {
	target := input.Param("target")
	if target != "team" && target != "channel" {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose whether to add the group to the team or to a channel.")
	}
	if input.Param("group") == "" {
		return nil, dashboard.Error(http.StatusBadRequest, "Enter a Google Group e-mail address or name.")
	}
	groupEmail, err := p.normalizeGoogleGroupEmail(input.Param("group"))
	if err != nil {
		return nil, dashboard.Error(http.StatusBadRequest, err.Error())
	}
	var channel *model.Channel
	if target == "channel" {
		var appErr *model.AppError
		channel, appErr = p.googleGroupSyncChannel(&model.CommandArgs{TeamId: team.Id, ChannelId: input.ChannelID})
		if appErr != nil || channel == nil {
			return nil, dashboard.Error(http.StatusBadRequest, "Choose an active public or private channel in this team.")
		}
		if message := p.googleGroupChannelMemberPermissionMessage(userID, channel); message != "" {
			return nil, dashboard.Error(http.StatusForbidden, message)
		}
	} else {
		if !p.googleGroupTeamAdmin(userID, team.Id) {
			return nil, dashboard.Error(http.StatusForbidden, "Only system or team admins can add Google Group members to a team.")
		}
		if message := p.googleGroupTeamPermissionMessage(userID, team.Id, model.PermissionAddUserToTeam, "add"); message != "" {
			return nil, dashboard.Error(http.StatusForbidden, message)
		}
	}
	actingEmail, err := p.googleGroupActingEmail(userID)
	if err != nil {
		return nil, dashboard.Error(http.StatusBadRequest, err.Error())
	}
	snapshot, _, err := p.googleGroupChannelSnapshot(groupEmail, actingEmail)
	if err != nil {
		p.API.LogWarn("Could not read Google Group for a dashboard preview", "group", groupEmail, "error", err.Error())
		return nil, dashboard.Error(http.StatusBadGateway, fmt.Sprintf("Could not read Google Group %s: %s", groupEmail, googleDashboardError(err)))
	}
	if message := p.googleGroupChannelPermissionMessage(userID, team.Id, len(snapshot.Members)); message != "" {
		return nil, dashboard.Error(http.StatusForbidden, message)
	}
	preview, appErr := p.googleGroupAddPreview(snapshot, team, channel)
	if appErr != nil {
		return nil, appErr
	}
	request.team, request.channel, request.groupEmail = team, channel, snapshot.Group.Email
	request.auditLevel = auditUsers
	if len(snapshot.Members) > p.getConfiguration().GoogleGroupChannelTeamAdminThreshold {
		request.auditLevel = auditLarge
	}
	return preview, nil
}

// googleGroupAddPreview lists the members that the one-off add command would
// add, using the same account-resolution rules.
func (p *Plugin) googleGroupAddPreview(snapshot *groupapi.Snapshot, team *model.Team, channel *model.Channel) (*dashboard.Preview, *model.AppError) {
	channelID, destination, kind, after := "", "team "+team.DisplayName, "add to team", "Team member"
	if channel != nil {
		channelID, destination, kind, after = channel.Id, "~"+channel.Name, "add to channel", "Channel member"
	}
	preview := &dashboard.Preview{
		Summary:  fmt.Sprintf("Add members of Google Group %s (%d members, including indirect) to %s.", snapshot.Group.Email, len(snapshot.Members), destination),
		Changes:  []dashboard.Change{},
		Warnings: []string{"This is a one-off addition; no sync is configured and nobody is removed."},
	}
	seen := make(map[string]bool)
	var noAccount, notTeamMember []string
	nonUsers := 0
	for _, member := range snapshot.Members {
		if member.Email != "" && !strings.EqualFold(member.Type, "USER") {
			nonUsers++
		}
		user, status, err := p.googleGroupAddCandidate(member, team.Id, channelID)
		if err != nil {
			p.API.LogWarn("Could not check a Google Group member for a dashboard preview", "group", snapshot.Group.Email, "error", err.Error())
			return nil, dashboard.Error(http.StatusInternalServerError, "Could not check Mattermost accounts for the group members.")
		}
		switch status {
		case googleGroupAddNoAccount:
			noAccount = append(noAccount, member.Email)
		case googleGroupAddNotTeamMember:
			notTeamMember = append(notTeamMember, "@"+user.Username)
		case googleGroupAddMissing:
			if seen[user.Id] {
				continue
			}
			seen[user.Id] = true
			if len(preview.Changes) == dashboard.MaxChanges {
				return nil, dashboard.Error(http.StatusBadRequest, fmt.Sprintf("More than %d members would be added.", dashboard.MaxChanges))
			}
			change := dashboard.Change{Kind: kind, UserID: user.Id, Username: user.Username, Before: "Not a member", After: after}
			if channel != nil {
				change.ChannelID, change.Channel = channel.Id, channel.DisplayName
			}
			preview.Changes = append(preview.Changes, change)
		}
	}
	if len(noAccount) > 0 {
		preview.Warnings = append(preview.Warnings, dashboardNameList("Skipped members without a Mattermost account", noAccount))
	}
	if len(notTeamMember) > 0 {
		preview.Warnings = append(preview.Warnings, dashboardNameList("Skipped users that are not members of the team", notTeamMember))
	}
	if nonUsers > 0 {
		preview.Warnings = append(preview.Warnings, fmt.Sprintf("Skipped %d nested groups or other non-user entries; their users are included as indirect members.", nonUsers))
	}
	dashboard.SortChanges(preview)
	return preview, nil
}

// googleDashboardError describes a Google failure without raw API responses.
func googleDashboardError(err error) string {
	if googlePermissionDenied(err) {
		return googleUserFacingError(err)
	}
	var status interface{ HTTPStatus() (string, int) }
	if errors.As(err, &status) {
		source, code := status.HTTPStatus()
		return fmt.Sprintf("%s returned HTTP %d. See the server logs.", source, code)
	}
	return "see the server logs."
}

func (p *Plugin) applyAdminPreview(ctx context.Context, userID string, input dashboard.Input, preview *dashboard.Preview, request *adminDashboardRequest) map[string]any {
	if input.Action == teamRemovalDashboardAction {
		return p.applyTeamRemovalPreview(ctx, userID, preview, request)
	}
	return p.applyGroupAddPreview(ctx, preview, request)
}

func (p *Plugin) applyTeamRemovalPreview(ctx context.Context, userID string, preview *dashboard.Preview, request *adminDashboardRequest) map[string]any {
	result := map[string]any{"completed": 0, "failed": 0, "queued": 0}
	if request.teamRemoval == nil || !dashboard.AvailableDuringApply(ctx) {
		result["message"] = "The feature or your permissions changed. Nothing was scheduled."
		return result
	}
	job := request.teamRemoval.Job
	message, err := p.saveNewTeamRemoval(job, request.team)
	if err != nil {
		p.reportError("Dashboard team removal failed", "job_id", job.ID, "team_id", job.TargetID, "requester_id", userID, "error", err)
		result["failed"] = len(preview.Changes)
		result["message"] = "Could not schedule the removal. Nothing was changed. Check the server logs."
		return result
	}
	result["queued"] = len(preview.Changes)
	result["message"] = message
	return result
}

func (p *Plugin) applyGroupAddPreview(ctx context.Context, preview *dashboard.Preview, request *adminDashboardRequest) map[string]any {
	completed, failed := 0, 0
	var firstErr error
	stopped := false
	for _, change := range preview.Changes {
		if !dashboard.AvailableDuringApply(ctx) {
			stopped = true
			break
		}
		var err error
		if request.channel != nil {
			_, err = p.addGoogleGroupChannelMember(request.channel.Id, change.UserID, change.Username)
		} else {
			_, err = p.addGoogleGroupTeamMember(request.team.Id, change.UserID, change.Username)
		}
		if err != nil {
			failed++
			firstErr = errors.Join(firstErr, err)
			continue
		}
		completed++
	}
	destination := "team " + request.team.DisplayName
	if request.channel != nil {
		destination = "~" + request.channel.Name
	}
	message := fmt.Sprintf("Added %d members of %s to %s. No sync was configured.", completed, request.groupEmail, destination)
	if failed > 0 {
		p.reportError("Dashboard Google Group addition partially failed", "group", request.groupEmail, "team_id", request.team.Id,
			"failed", failed, "error", firstErr)
		message = fmt.Sprintf("Added %d members of %s to %s, but %d could not be added. Check the server logs.", completed, request.groupEmail, destination, failed)
	}
	if stopped {
		message += fmt.Sprintf(" Stopped after %d changes because the feature or your permissions changed.", completed+failed)
	}
	return map[string]any{"completed": completed, "failed": failed, "queued": 0, "message": message}
}

func (p *Plugin) dashboardStatus(_ context.Context) []dashboard.StatusItem {
	config := p.getConfiguration()
	items := []dashboard.StatusItem{p.configState.StatusItem()}
	if config.teamRemovalSettingsError != nil {
		items = append(items, dashboard.StatusItem{Label: "Scheduled removal settings", Value: "Invalid", Level: dashboard.LevelError, Detail: "Dated removals are rejected until the settings are fixed."})
	}
	items = append(items,
		dashboard.Feature("Team and channel operations", config.ChannelSyncEnabled),
		dashboard.Feature("Group management", config.GroupManagementEnabled),
		dashboard.Feature("Usergroup sync", config.UsergroupSyncEnabled),
	)
	anyFeature := config.ChannelSyncEnabled || config.GroupManagementEnabled || config.UsergroupSyncEnabled
	configured := func(label, value string) dashboard.StatusItem {
		if strings.TrimSpace(value) != "" {
			return dashboard.StatusItem{Label: label, Value: "Configured", Level: dashboard.LevelOK}
		}
		if anyFeature {
			return dashboard.StatusItem{Label: label, Value: "Not configured", Level: dashboard.LevelWarning}
		}
		return dashboard.StatusItem{Label: label, Value: "Not configured", Level: dashboard.LevelInfo}
	}
	items = append(items,
		configured("Google service account key", config.GoogleGroupsSyncServiceAccountKey),
		configured("Google admin e-mail", config.GoogleGroupsSyncAdminEmail),
		dashboard.Channel("Error channel", config.ErrorChannelID),
		dashboard.Channel("Audit channel", config.AuditChannelID),
	)
	auditLevel := config.AuditLevel
	if auditLevel == "" {
		auditLevel = auditNone
	}
	items = append(items, dashboard.StatusItem{Label: "Audit level", Value: auditLevel, Level: dashboard.LevelInfo})
	if config.UsergroupSyncEnabled {
		items = append(items,
			dashboard.StatusItem{Label: "Usergroup syncs configured", Value: fmt.Sprint(len(config.GoogleGroupsUsergroupSyncs)), Level: dashboard.LevelInfo},
			dashboard.Channel("Usergroup sync report channel", config.GoogleGroupsUsergroupSyncReportChannelID),
		)
		if config.GoogleGroupsUsergroupSyncReportOnly {
			items = append(items, dashboard.StatusItem{Label: "Usergroup sync mode", Value: "Report only", Level: dashboard.LevelInfo})
		}
		if config.GoogleGroupsUsergroupSyncReportChannelID != "" {
			var alert usergroupAlertState
			if data, appErr := p.API.KVGet(usergroupAlertKeyPrefix + config.GoogleGroupsUsergroupSyncReportChannelID); appErr != nil {
				items = append(items, dashboard.StatusItem{Label: "Usergroup sync report", Value: "Unknown", Level: dashboard.LevelWarning, Detail: "Could not read the report state."})
			} else if len(data) > 0 && json.Unmarshal(data, &alert) == nil && alert.Pending {
				items = append(items, dashboard.StatusItem{Label: "Usergroup sync report", Value: "Update pending", Level: dashboard.LevelWarning, Detail: "The latest report could not be posted yet and will be retried."})
			}
		}
	}
	items = append(items, dashboard.StatusItem{Label: "Sync mode", Value: config.GoogleGroupsSyncMode, Level: dashboard.LevelInfo})
	items = append(items, p.syncMappingStatus()...)
	return append(items, p.teamRemovalStatus()...)
}

func (p *Plugin) syncMappingStatus() []dashboard.StatusItem {
	records, err := p.googleGroupSyncRecords()
	if err != nil {
		p.API.LogWarn("Could not read Google Group syncs for the dashboard status", "error", err.Error())
		return []dashboard.StatusItem{{Label: "Google Group syncs", Value: "Unknown", Level: dashboard.LevelError, Detail: "Could not read the stored syncs."}}
	}
	now := time.Now().UnixMilli()
	channels, teams, expired := 0, 0, 0
	for _, record := range records {
		if record.Job.ChannelID == "" {
			teams++
		} else {
			channels++
		}
		if record.Job.DeadlineAt != 0 && now >= record.Job.DeadlineAt {
			expired++
		}
	}
	items := []dashboard.StatusItem{
		{Label: "Channel syncs", Value: fmt.Sprint(channels), Level: dashboard.LevelInfo},
		{Label: "Team syncs", Value: fmt.Sprint(teams), Level: dashboard.LevelInfo},
	}
	if expired > 0 {
		items = append(items, dashboard.StatusItem{Label: "Expired syncs awaiting cleanup", Value: fmt.Sprint(expired), Level: dashboard.LevelWarning,
			Detail: "They are removed by the sync worker while team and channel operations are on."})
	}
	return items
}

func (p *Plugin) teamRemovalStatus() []dashboard.StatusItem {
	jobs, err := p.scheduledMembershipJobs()
	if err != nil {
		p.API.LogWarn("Could not read scheduled team removals for the dashboard status", "error", err.Error())
		return []dashboard.StatusItem{{Label: "Scheduled team removals", Value: "Unknown", Level: dashboard.LevelError, Detail: "Could not read the stored removals."}}
	}
	items := []dashboard.StatusItem{{Label: "Scheduled team removals", Value: fmt.Sprint(len(jobs)), Level: dashboard.LevelInfo}}
	next, running, waiting, retrying := "", 0, 0, 0
	for _, job := range jobs {
		if job.Date != "" && (next == "" || job.Date < next) {
			next = job.Date
		}
		if job.Date == "" || job.State == scheduledmembership.StateApplying {
			running++
		}
		if job.MissingGroupsReported {
			waiting++
		}
		if job.WarningRetryAt != 0 {
			retrying++
		}
	}
	if next != "" {
		items = append(items, dashboard.StatusItem{Label: "Next scheduled removal", Value: next, Level: dashboard.LevelInfo})
	}
	if running > 0 {
		items = append(items, dashboard.StatusItem{Label: "Team removals in progress", Value: fmt.Sprint(running), Level: dashboard.LevelInfo})
	}
	if waiting > 0 {
		items = append(items, dashboard.StatusItem{Label: "Team removals waiting for exempt groups", Value: fmt.Sprint(waiting), Level: dashboard.LevelWarning,
			Detail: "An allowed-missing exempt Google Group does not exist yet."})
	}
	if retrying > 0 {
		items = append(items, dashboard.StatusItem{Label: "Team removal warnings to retry", Value: fmt.Sprint(retrying), Level: dashboard.LevelWarning,
			Detail: "Some warning direct messages failed and will be retried once."})
	}
	return items
}
