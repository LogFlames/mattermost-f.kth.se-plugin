package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/googlehttp"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/groupapi"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/scheduledmembership"
	"github.com/mattermost/mattermost/server/public/model"
)

const (
	googleGroupSyncPrefix          = "google_group_sync_"
	googleGroupContinuousStateKey  = "google_continuous_sync_state"
	googleGroupConfirmationPrefix  = "google_group_confirmation_"
	googleGroupConfirmationID      = "google_group_confirmation"
	googleGroupSyncEvery           = time.Hour
	googleGroupSyncDisplayTimeZone = "Europe/Stockholm"
	googleCloudIdentityURL         = "https://cloudidentity.googleapis.com/v1"
	googleCloudIdentityReadScope   = "https://www.googleapis.com/auth/cloud-identity.groups.readonly"
	googleCloudIdentityWriteScope  = "https://www.googleapis.com/auth/cloud-identity.groups"
)

type googleGroupSync struct {
	GroupEmail     string `json:"group_email"`
	GroupName      string `json:"group_name"`
	TeamID         string `json:"team_id"`
	ChannelID      string `json:"channel_id"`
	CreatedBy      string `json:"created_by"`
	ActingEmail    string `json:"acting_email"`
	RequesterEmail string `json:"requester_email,omitempty"`
	DelegatedEmail string `json:"delegated_email,omitempty"`
	AdminFallback  bool   `json:"admin_fallback,omitempty"`
	DeadlineAt     int64  `json:"deadline_at"`
	LastSyncedAt   int64  `json:"last_synced_at"`
}

type googleGroupSyncRecord struct {
	Key  string
	Data []byte
	Job  googleGroupSync
}

type googleGroupSyncPreview struct {
	Key          string `json:"key"`
	GroupEmail   string `json:"group_email"`
	RecordHash   string `json:"record_hash"`
	SnapshotHash string `json:"snapshot_hash"`
	ActingEmail  string `json:"acting_email,omitempty"`
}

type googleGroupConfirmation struct {
	Action           string                     `json:"action"`
	UserID           string                     `json:"user_id"`
	RequesterEmail   string                     `json:"requester_email,omitempty"`
	TeamID           string                     `json:"team_id"`
	ChannelID        string                     `json:"channel_id"`
	TargetTeam       bool                       `json:"target_team,omitempty"`
	AlsoInviteToTeam bool                       `json:"also_invite_to_team,omitempty"`
	GroupEmail       string                     `json:"group_email"`
	MemberEmail      string                     `json:"member_email,omitempty"`
	MemberUserID     string                     `json:"member_user_id,omitempty"`
	ActingEmail      string                     `json:"acting_email"`
	SnapshotEmail    string                     `json:"snapshot_email,omitempty"`
	DeadlineAt       int64                      `json:"deadline_at,omitempty"`
	SnapshotHash     string                     `json:"snapshot_hash"`
	SyncRecordHash   string                     `json:"sync_record_hash,omitempty"`
	ExpiresAt        int64                      `json:"expires_at"`
	TargetChannelID  string                     `json:"target_channel_id,omitempty"`
	SyncPreviews     []googleGroupSyncPreview   `json:"sync_previews,omitempty"`
	MemberCount      int                        `json:"member_count,omitempty"`
	ScheduledJob     *scheduledmembership.Job   `json:"scheduled_job,omitempty"`
	ScheduledJobID   string                     `json:"scheduled_job_id,omitempty"`
	ScheduledTargets []scheduledmembership.Item `json:"scheduled_targets,omitempty"`
}

func googleUserFacingError(err error) string {
	var accessErr *googleGroupAccessError
	if errors.As(err, &accessErr) {
		return accessErr.operation + ": " + googleUserFacingError(accessErr.err)
	}
	var tokenErr *googlehttp.TokenError
	if errors.As(err, &tokenErr) {
		if tokenErr.Status == http.StatusBadRequest && tokenErr.Code == "invalid_grant" &&
			strings.EqualFold(strings.TrimSpace(tokenErr.Description), "Invalid email or User ID") {
			return "Google could not find the account used for this operation. This probably means that your Mattermost e-mail needs to be refreshed, try logging in to Mattermost again. Otherwise, contact an admin."
		}
		if (tokenErr.Status == http.StatusBadRequest || tokenErr.Status == http.StatusUnauthorized) && tokenErr.Code == "unauthorized_client" {
			return "Google did not authorize the service account. Contact an admin."
		}
	}

	if googlePermissionDenied(err) {
		return "Google denied this operation. Your associated Google account does not have permission to perform this operation. Contact an admin if you believe this is wrong."
	}
	return err.Error()
}

func googlePermissionDenied(err error) bool {
	var apiErr *googlehttp.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden {
		return false
	}
	var details struct {
		Error struct {
			Status string `json:"status"`
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(apiErr.Body), &details) != nil {
		return false
	}
	for _, item := range details.Error.Errors {
		if item.Reason == "forbidden" || item.Reason == "insufficientPermissions" {
			return true
		}
	}
	return len(details.Error.Errors) == 0 && details.Error.Status == "PERMISSION_DENIED"
}

func (p *Plugin) googleGroupCommand(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	fields := strings.Fields(args.Command)
	if len(fields) < 3 || fields[1] != "group" {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "Usage: `/google group add|remove|team|sync|manage ...`"}, nil
	}
	switch fields[2] {
	case "sync":
		return p.googleGroupSyncCommand(args)
	case "team":
		return p.googleGroupTeamCommand(args)
	case "manage":
		return p.googleGroupMemberCommand(args)
	default:
		return p.googleGroupChannelCommand(args)
	}
}

func (p *Plugin) googleGroupSyncCommand(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	return p.googleGroupSyncCommandForTarget(args, false)
}

func (p *Plugin) googleGroupTeamCommand(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	fields := strings.Fields(args.Command)
	if len(fields) < 4 {
		response.Text = p.withTeamRemovalAdminTip(args.UserId, "Usage: `/google group team add|remove|sync ...`")
		return response, nil
	}
	if fields[3] == "sync" {
		targetArgs := *args
		targetArgs.Command = "/google group sync " + strings.Join(fields[4:], " ")
		return p.googleGroupSyncCommandForTarget(&targetArgs, true)
	}
	if !p.googleGroupTeamAdmin(args.UserId, args.TeamId) {
		response.Text = "Only team admins can manage Google Groups for a team."
		return response, nil
	}
	switch fields[3] {
	case "add", "remove":
		return p.googleGroupTeamMemberCommand(args, fields[3])
	default:
		response.Text = p.withTeamRemovalAdminTip(args.UserId, "Usage: `/google group team add|remove|sync ...`")
		return response, nil
	}
}

func (p *Plugin) googleGroupSyncCommandForTarget(args *model.CommandArgs, teamTarget bool) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	fields := strings.Fields(args.Command)
	if len(fields) >= 4 && fields[3] == "stop" {
		return p.googleGroupSyncStopCommand(args, teamTarget, fields)
	}
	if !p.googleGroupTeamAdmin(args.UserId, args.TeamId) {
		response.Text = "Only system or team admins can manage Google Group syncs."
		return response, nil
	}
	usagePrefix := "/google group sync"
	if teamTarget {
		usagePrefix = "/google group team sync"
	}
	if len(fields) < 4 {
		response.Text = googleGroupSyncUsage(teamTarget,
			fmt.Sprintf("Usage: `%s start GROUP_EMAIL YYYY-MM-DD / stop GROUP_EMAIL / list`", usagePrefix))
		return response, nil
	}

	switch fields[3] {
	case "now":
		if teamTarget {
			response.Text = googleGroupSyncUsage(true,
				"Usage: `/google group team sync start GROUP_EMAIL YYYY-MM-DD / stop GROUP_EMAIL / list`")
			return response, nil
		}
		if len(fields) != 4 {
			response.Text = "Usage: `/google group sync now`"
			return response, nil
		}
		return p.googleGroupSyncNow(args)
	case "list":
		if len(fields) != 4 {
			response.Text = googleGroupSyncUsage(teamTarget, fmt.Sprintf("Usage: `%s list`", usagePrefix))
			return response, nil
		}
		return p.listGoogleGroupSyncs(args)
	case "start":
		alsoInviteToTeam := len(fields) == 7 && fields[6] == "--also-invite-to-team"
		if (len(fields) != 6 && !alsoInviteToTeam) || (teamTarget && len(fields) != 6) {
			flagHint := " [--also-invite-to-team]"
			if teamTarget {
				flagHint = ""
			}
			response.Text = googleGroupSyncUsage(teamTarget,
				fmt.Sprintf("Usage: `%s start GROUP_EMAIL YYYY-MM-DD%s`", usagePrefix, flagHint))
			return response, nil
		}
		groupEmail, err := p.normalizeGoogleGroupEmail(fields[4])
		if err != nil {
			response.Text = err.Error()
			return response, nil
		}
		deadline, err := parseGoogleGroupDeadline(fields[5], time.Now())
		if err != nil {
			response.Text = err.Error()
			return response, nil
		}
		if message := p.googleGroupSyncDeadlinePermissionMessage(args.UserId, deadline, time.Now()); message != "" {
			response.Text = message
			return response, nil
		}
		channel, appErr := p.googleGroupSyncChannel(args)
		if appErr != nil {
			return nil, appErr
		}
		if channel == nil {
			response.Text = "Run this command in an active public or private team channel."
			return response, nil
		}
		if err := p.requireGoogleSyncChannelMember(channel.Id, args.UserId); err != nil {
			response.Text = err.Error()
			return response, nil
		}
		if !teamTarget {
			if message := p.googleGroupChannelMemberPermissionMessage(args.UserId, channel); message != "" {
				response.Text = message
				return response, nil
			}
		}
		if teamTarget || alsoInviteToTeam {
			if message := p.googleGroupTeamPermissionMessage(args.UserId, args.TeamId, model.PermissionAddUserToTeam, "add"); message != "" {
				response.Text = message
				return response, nil
			}
		}
		actorEmail, err := p.googleGroupActingEmail(args.UserId)
		if err != nil {
			response.Text = err.Error()
			return response, nil
		}
		snapshot, snapshotEmail, err := p.googleGroupChannelSnapshot(groupEmail, actorEmail)
		if err != nil {
			response.Text = fmt.Sprintf("Could not read Google Group %q: %s", groupEmail, googleUserFacingError(err))
			return response, nil
		}
		if message := p.googleGroupChannelPermissionMessage(args.UserId, args.TeamId, len(snapshot.Members)); message != "" {
			response.Text = message
			return response, nil
		}
		channelKey := googleGroupSyncKey(args.TeamId, channel.Id, groupEmail)
		teamKey := googleGroupSyncKey(args.TeamId, "", groupEmail)
		keys := []string{channelKey}
		if teamTarget {
			keys = []string{teamKey}
		} else if alsoInviteToTeam {
			keys = append(keys, teamKey)
		}
		for _, key := range keys {
			data, appErr := p.API.KVGet(key)
			if appErr != nil {
				return nil, appErr
			}
			if len(data) != 0 {
				response.Text = "This Google Group already has a sync configured for that target. Stop it first to replace its deadline."
				return response, nil
			}
		}
		plan := googleGroupConfirmation{
			Action: "sync_add", UserID: args.UserId, TeamID: args.TeamId, ChannelID: args.ChannelId,
			TargetTeam: teamTarget, AlsoInviteToTeam: alsoInviteToTeam,
			GroupEmail: groupEmail, ActingEmail: actorEmail, SnapshotEmail: snapshotEmail, DeadlineAt: deadline,
			SnapshotHash: googleGroupSnapshotHash(snapshot),
		}
		requesterEmail, err := p.googleGroupOwnActingEmail(args.UserId)
		if err != nil {
			response.Text = err.Error()
			return response, nil
		}
		plan.RequesterEmail = requesterEmail
		schedule := googleGroupSyncScheduleDescription(p.getConfiguration())
		action := fmt.Sprintf("Add this group to the channel and sync it %s through %s (UTC)?", schedule, time.UnixMilli(deadline).UTC().Format("2006-01-02"))
		confirmationChannelName := channel.Name
		if teamTarget {
			action = fmt.Sprintf("Add this group to the team and sync it %s through %s (UTC)?", schedule, time.UnixMilli(deadline).UTC().Format("2006-01-02"))
			confirmationChannelName = ""
		} else if alsoInviteToTeam {
			action = fmt.Sprintf("Add this group to the channel and team and sync it %s through %s (UTC)?", schedule, time.UnixMilli(deadline).UTC().Format("2006-01-02"))
		}
		return p.openGoogleGroupConfirmation(args, plan, snapshot, confirmationChannelName, action)
	default:
		response.Text = googleGroupSyncUsage(teamTarget,
			fmt.Sprintf("Usage: `%s start GROUP_EMAIL YYYY-MM-DD / stop GROUP_EMAIL / list`", usagePrefix))
		return response, nil
	}
}

func googleGroupSyncUsage(teamTarget bool, detail string) string {
	if !teamTarget {
		return detail
	}
	return "Usage: `/google group team sync start|stop|list`\n" + detail
}

func googleGroupSyncScheduleDescription(config *configuration) string {
	if config != nil && config.GoogleGroupsSyncMode == "continuous" {
		return fmt.Sprintf("immediately, then continuously with a %d-second delay between operations", config.GoogleGroupsSyncDelaySeconds)
	}
	return "immediately, then hourly"
}

func (p *Plugin) googleGroupSyncStopCommand(args *model.CommandArgs, teamTarget bool, fields []string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	usagePrefix := "/google group sync"
	if teamTarget {
		usagePrefix = "/google group team sync"
	}
	if len(fields) != 5 {
		response.Text = googleGroupSyncUsage(teamTarget, fmt.Sprintf("Usage: `%s stop GROUP_EMAIL`", usagePrefix))
		return response, nil
	}
	groupEmail, err := p.normalizeGoogleGroupEmail(fields[4])
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	channel, appErr := p.googleGroupSyncChannel(args)
	if appErr != nil {
		return nil, appErr
	}
	if channel == nil {
		response.Text = "Run this command in an active public or private team channel."
		return response, nil
	}
	if err := p.requireGoogleSyncChannelMember(channel.Id, args.UserId); err != nil {
		response.Text = err.Error()
		return response, nil
	}

	channelID := args.ChannelId
	if teamTarget {
		channelID = ""
	}
	key := googleGroupSyncKey(args.TeamId, channelID, groupEmail)
	data, appErr := p.API.KVGet(key)
	if appErr != nil {
		return nil, appErr
	}
	if len(data) == 0 {
		target := "channel"
		if teamTarget {
			target = "team"
		}
		response.Text = fmt.Sprintf("Google Group %q does not have a sync configured for this %s.", groupEmail, target)
		return response, nil
	}
	var job googleGroupSync
	if err := json.Unmarshal(data, &job); err != nil {
		return nil, model.NewAppError("googleGroupSyncStopCommand", "plugin.google_groups.sync", nil, err.Error(), http.StatusInternalServerError)
	}
	if job.TeamID != args.TeamId || job.ChannelID != channelID || !strings.EqualFold(job.GroupEmail, groupEmail) {
		return nil, model.NewAppError("googleGroupSyncStopCommand", "plugin.google_groups.sync", nil, "sync record does not match its key", http.StatusInternalServerError)
	}
	if (job.CreatedBy == "" || job.CreatedBy != args.UserId) && !p.googleGroupTeamAdmin(args.UserId, args.TeamId) {
		response.Text = "Only the sync creator or a system/team admin can stop this Google Group sync."
		return response, nil
	}

	plan := googleGroupConfirmation{
		Action: "sync_remove", UserID: args.UserId, TeamID: args.TeamId, ChannelID: args.ChannelId,
		TargetTeam: teamTarget, GroupEmail: job.GroupEmail, SyncRecordHash: googleGroupRecordHash(data),
	}
	target := "channel ~" + strings.ReplaceAll(channel.Name, "`", "'")
	if teamTarget {
		target = "this team"
	}
	introduction := fmt.Sprintf(
		"Stop syncing Google Group `%s` to %s? Future additions will stop; existing Mattermost members will remain.",
		strings.ReplaceAll(job.GroupEmail, "`", "'"), target,
	)
	return p.openGoogleGroupConfirmationText(args, plan, introduction)
}

func (p *Plugin) googleGroupChannelCommand(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	fields := strings.Fields(args.Command)
	if len(fields) != 4 || (fields[2] != "add" && fields[2] != "remove") {
		response.Text = "Usage: `/google group add|remove GROUP_EMAIL`"
		return response, nil
	}
	groupEmail, err := p.normalizeGoogleGroupEmail(fields[3])
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	channel, appErr := p.googleGroupSyncChannel(args)
	if appErr != nil {
		return nil, appErr
	}
	if channel == nil {
		response.Text = "Run this command in an active public or private team channel."
		return response, nil
	}
	if err := p.requireGoogleSyncChannelMember(channel.Id, args.UserId); err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if message := p.googleGroupChannelMemberPermissionMessage(args.UserId, channel); message != "" {
		response.Text = message
		return response, nil
	}
	actingEmail, err := p.googleGroupActingEmail(args.UserId)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	snapshot, snapshotEmail, err := p.googleGroupChannelSnapshot(groupEmail, actingEmail)
	if err != nil {
		response.Text = fmt.Sprintf("Could not read Google Group %q: %s", groupEmail, googleUserFacingError(err))
		return response, nil
	}
	if message := p.googleGroupChannelPermissionMessage(args.UserId, args.TeamId, len(snapshot.Members)); message != "" {
		response.Text = message
		return response, nil
	}
	plan := googleGroupConfirmation{
		Action: "channel_" + fields[2], UserID: args.UserId, TeamID: args.TeamId, ChannelID: channel.Id,
		GroupEmail: groupEmail, ActingEmail: actingEmail, SnapshotEmail: snapshotEmail, SnapshotHash: googleGroupSnapshotHash(snapshot),
	}
	description := "Add this group's users to the channel once, without configuring a sync?"
	if fields[2] == "remove" {
		description = "Remove this group's users from the channel once? You will not be removed; active syncs may add members again."
	}
	return p.openGoogleGroupConfirmation(args, plan, snapshot, channel.Name, description)
}

func (p *Plugin) googleGroupTeamMemberCommand(args *model.CommandArgs, action string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	fields := strings.Fields(args.Command)
	if isTeamRemovalAdminCommand(fields) && p.isSystemAdmin(args.UserId) {
		return p.teamRemovalAdminCommand(args, fields)
	}
	if len(fields) != 5 || isTeamRemovalAdminCommand(fields) {
		response.Text = p.withTeamRemovalAdminTip(args.UserId, "Usage: `/google group team add|remove GROUP_EMAIL`")
		return response, nil
	}
	groupEmail, err := p.normalizeGoogleGroupEmail(fields[4])
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	permission, actionDescription := model.PermissionAddUserToTeam, "add"
	if action == "remove" {
		permission, actionDescription = model.PermissionRemoveUserFromTeam, "remove"
	}
	if message := p.googleGroupTeamPermissionMessage(args.UserId, args.TeamId, permission, actionDescription); message != "" {
		response.Text = message
		return response, nil
	}
	channel, appErr := p.googleGroupSyncChannel(args)
	if appErr != nil {
		return nil, appErr
	}
	if channel == nil {
		response.Text = "Run this command in an active public or private team channel."
		return response, nil
	}
	if err := p.requireGoogleSyncChannelMember(channel.Id, args.UserId); err != nil {
		response.Text = err.Error()
		return response, nil
	}
	actingEmail, err := p.googleGroupActingEmail(args.UserId)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	snapshot, snapshotEmail, err := p.googleGroupChannelSnapshot(groupEmail, actingEmail)
	if err != nil {
		response.Text = fmt.Sprintf("Could not read Google Group %q: %s", groupEmail, googleUserFacingError(err))
		return response, nil
	}
	if message := p.googleGroupChannelPermissionMessage(args.UserId, args.TeamId, len(snapshot.Members)); message != "" {
		response.Text = message
		return response, nil
	}
	plan := googleGroupConfirmation{
		Action: "team_" + action, UserID: args.UserId, TeamID: args.TeamId, ChannelID: channel.Id,
		GroupEmail: groupEmail, ActingEmail: actingEmail, SnapshotEmail: snapshotEmail,
		SnapshotHash: googleGroupSnapshotHash(snapshot),
	}
	description := "Add this group's users to the team once, without configuring a sync?"
	if action == "remove" {
		description = "Remove this group's users from the team once? Active syncs may add them again."
	}
	return p.openGoogleGroupConfirmation(args, plan, snapshot, "", description)
}

func (p *Plugin) googleGroupMemberCommand(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	fields := strings.Fields(args.Command)
	if len(fields) < 5 || (fields[4] == "get" && len(fields) != 5) ||
		((fields[4] == "add" || fields[4] == "remove") && len(fields) != 6) ||
		(fields[4] != "get" && fields[4] != "add" && fields[4] != "remove") {
		response.Text = "Usage: `/google group manage GROUP_EMAIL get / GROUP_EMAIL add/remove @USERNAME`"
		return response, nil
	}
	groupEmail, err := p.normalizeGoogleGroupEmail(fields[3])
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	actingEmail, err := p.googleGroupOwnActingEmail(args.UserId)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if fields[4] == "get" {
		snapshot, err := p.googleGroupSnapshot(groupEmail, actingEmail, false)
		if err != nil {
			response.Text = fmt.Sprintf("Could not read Google Group %q: %s", groupEmail, googleUserFacingError(err))
			return response, nil
		}
		lines := make([]string, 0, len(snapshot.Members))
		for _, member := range snapshot.Members {
			identifier := member.Email
			if identifier == "" {
				identifier = member.Name
			}
			if identifier == "" {
				lines = append(lines, "- _Member without an identifier_")
			} else {
				lines = append(lines, "- `"+strings.ReplaceAll(identifier, "`", "'")+"`")
			}
		}
		if len(lines) == 0 {
			lines = append(lines, "_No direct members_")
		}
		response.Text = fmt.Sprintf("#### Direct members of `%s`\n\n%s", strings.ReplaceAll(snapshot.Group.Email, "`", "'"), strings.Join(lines, "\n"))
		p.auditAt(auditUsers, fmt.Sprintf("User `%s` viewed direct members of Google Group `%s`.", args.UserId, snapshot.Group.Email))
		return response, nil
	}
	user, err := p.migrationMattermostUser(fields[5])
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	memberEmail, ok := p.googleOrganizationEmail(user.Email)
	if user.DeleteAt != 0 || user.IsBot || !ok || p.isGoogleFallbackEmail(memberEmail) {
		response.Text = "The selected user must have an active non-fallback Google Workspace account in the configured domain."
		return response, nil
	}
	if fields[4] == "remove" && (user.Id == args.UserId || strings.EqualFold(memberEmail, actingEmail)) {
		response.Text = "You cannot remove yourself from a Google Group with this command."
		return response, nil
	}
	snapshot, err := p.googleGroupSnapshot(groupEmail, actingEmail, false)
	if err != nil {
		response.Text = fmt.Sprintf("Could not read Google Group %q: %s", groupEmail, googleUserFacingError(err))
		return response, nil
	}
	_, isMember := p.googleGroupMember(snapshot.Members, memberEmail)
	if fields[4] == "add" && isMember {
		response.Text = fmt.Sprintf("%s is already a member of %s.", memberEmail, googleGroupName(snapshot.Group))
		return response, nil
	}
	if fields[4] == "remove" && !isMember {
		response.Text = fmt.Sprintf("%s is not a direct user member of %s.", memberEmail, googleGroupName(snapshot.Group))
		return response, nil
	}
	plan := googleGroupConfirmation{
		Action: "manage_" + fields[4], UserID: args.UserId, TeamID: args.TeamId, ChannelID: args.ChannelId,
		GroupEmail: groupEmail, MemberEmail: memberEmail, MemberUserID: user.Id, ActingEmail: actingEmail,
		SnapshotHash: googleGroupSnapshotHash(snapshot),
	}
	description := fmt.Sprintf("Add `%s` to this Google Group?", memberEmail)
	if fields[4] == "remove" {
		description = fmt.Sprintf("Remove `%s` from this Google Group?", memberEmail)
	}
	return p.openGoogleGroupConfirmation(args, plan, snapshot, "", description)
}

func (p *Plugin) listGoogleGroupSyncs(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	channel, appErr := p.googleGroupSyncChannel(args)
	if appErr != nil {
		return nil, appErr
	}
	if channel == nil {
		response.Text = "Run this command in an active public or private team channel."
		return response, nil
	}
	if err := p.requireGoogleSyncChannelMember(channel.Id, args.UserId); err != nil {
		response.Text = err.Error()
		return response, nil
	}

	displayLocation, err := time.LoadLocation(googleGroupSyncDisplayTimeZone)
	if err != nil {
		return nil, model.NewAppError("listGoogleGroupSyncs", "plugin.google_groups.list", nil,
			fmt.Sprintf("load time zone %q: %v", googleGroupSyncDisplayTimeZone, err), http.StatusInternalServerError)
	}

	jobs, err := p.googleGroupSyncRecords()
	if err != nil {
		return nil, model.NewAppError("listGoogleGroupSyncs", "plugin.google_groups.list", nil, err.Error(), http.StatusInternalServerError)
	}
	sort.Slice(jobs, func(i, j int) bool {
		iTeamSync, jTeamSync := jobs[i].Job.ChannelID == "", jobs[j].Job.ChannelID == ""
		if iTeamSync != jTeamSync {
			return iTeamSync
		}
		iName, jName := jobs[i].Job.GroupName, jobs[j].Job.GroupName
		if iName == "" {
			iName = jobs[i].Job.GroupEmail
		}
		if jName == "" {
			jName = jobs[j].Job.GroupEmail
		}
		if !strings.EqualFold(iName, jName) {
			return strings.ToLower(iName) < strings.ToLower(jName)
		}
		return strings.ToLower(jobs[i].Job.GroupEmail) < strings.ToLower(jobs[j].Job.GroupEmail)
	})
	var lines []string
	creatorNames := make(map[string]string)
	now := time.Now()
	config := p.getConfiguration()
	cycle, cycleSeconds, err := googleGroupSyncCycleDescription(jobs, config, now)
	if err != nil {
		return nil, model.NewAppError("listGoogleGroupSyncs", "plugin.google_groups.list", nil, err.Error(), http.StatusInternalServerError)
	}
	actingEmail, err := p.googleGroupActingEmail(args.UserId)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	for _, record := range jobs {
		job := record.Job
		teamSync := job.ChannelID == ""
		if job.TeamID != args.TeamId || (!teamSync && job.ChannelID != channel.Id) || job.DeadlineAt <= now.UnixMilli() {
			continue
		}
		if _, _, err := p.googleGroupChannelSnapshot(job.GroupEmail, actingEmail); err != nil {
			p.reportError("Verify Google Group access for sync list failed", "group", job.GroupEmail, "user_id", args.UserId, "error", err)
			response.Text = "Could not verify access to a configured Google Group; no syncs were listed. Check Google permissions and server logs."
			return response, nil
		}
		creatorName, ok := creatorNames[job.CreatedBy]
		if !ok {
			creatorName = "@unknown"
			if job.CreatedBy != "" {
				creator, appErr := p.API.GetUser(job.CreatedBy)
				if appErr != nil && appErr.StatusCode != http.StatusNotFound {
					return nil, appErr
				}
				if appErr == nil && creator != nil && creator.Username != "" {
					creatorName = "@" + creator.Username
				}
			}
			creatorNames[job.CreatedBy] = creatorName
		}
		name := job.GroupName
		if name == "" {
			name = job.GroupEmail
		}
		target := "Channel"
		if teamSync {
			target = "Team"
		}
		account := strings.ReplaceAll(job.RequesterEmail, "`", "'")
		if account == "" {
			account = "unknown"
		}
		lastSynced := "First sync pending"
		if job.LastSyncedAt > 0 {
			lastSynced = fmt.Sprintf("Last synced: %s", formatGoogleGroupSyncTime(job.LastSyncedAt, displayLocation))
		}
		line := fmt.Sprintf("- **%s sync: %s** (`%s`)\n  - Started by: %s\n  - Scheduled Google account: `%s`\n  - Expires: %s UTC\n  - %s\n  - %s",
			target, strings.ReplaceAll(name, "`", "'"), strings.ReplaceAll(job.GroupEmail, "`", "'"),
			creatorName, account, time.UnixMilli(job.DeadlineAt).UTC().Format("2006-01-02"),
			lastSynced, googleGroupSyncNextDescriptionForMode(job, config, cycleSeconds, now, displayLocation))
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		response.Text = "No active Google Group syncs are configured for this team or channel."
	} else {
		response.Text = "#### Google Group syncs for `~" + strings.ReplaceAll(channel.Name, "`", "'") + "` and this team\n\n" + cycle + "\n\n" + strings.Join(lines, "\n\n")
	}
	p.auditAt(auditUsers, fmt.Sprintf("User `%s` listed Google Group syncs in team `%s`, channel `%s`.", args.UserId, args.TeamId, channel.Id))
	return response, nil
}

func formatGoogleGroupSyncTime(timestamp int64, location *time.Location) string {
	return time.UnixMilli(timestamp).In(location).Format("2006-01-02 15:04 MST")
}

func googleGroupNextSyncAt(job googleGroupSync, now time.Time) int64 {
	if job.LastSyncedAt <= 0 || job.DeadlineAt <= now.UnixMilli() {
		return 0
	}
	lastSynced := time.UnixMilli(job.LastSyncedAt).UTC()
	nextSync := time.Date(lastSynced.Year(), lastSynced.Month(), lastSynced.Day(), lastSynced.Hour(), 23, 0, 0, time.UTC)
	if !nextSync.After(lastSynced) {
		nextSync = nextSync.Add(time.Hour)
	}
	nextSyncAt := nextSync.UnixMilli()
	if nextSyncAt >= job.DeadlineAt {
		return 0
	}
	return nextSyncAt
}

func nextGoogleGroupSyncRun(now time.Time) time.Time {
	now = now.UTC()
	nextRun := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 23, 0, 0, time.UTC)
	if !nextRun.After(now) {
		nextRun = nextRun.Add(time.Hour)
	}
	return nextRun
}

func googleGroupSyncNextDescription(job googleGroupSync, now time.Time, location *time.Location) string {
	nextSyncAt := googleGroupNextSyncAt(job, now)
	if nextSyncAt > 0 {
		return fmt.Sprintf("Next sync: %s", formatGoogleGroupSyncTime(nextSyncAt, location))
	}
	if job.DeadlineAt <= now.UnixMilli() {
		return "No next sync (expired)"
	}
	if job.LastSyncedAt <= 0 {
		return "Next sync pending (first sync)"
	}
	return "No next sync before deadline"
}

func googleGroupSyncNextDescriptionForMode(job googleGroupSync, config *configuration, cycleSeconds int64, now time.Time, location *time.Location) string {
	if config.GoogleGroupsSyncMode == "continuous" && job.DeadlineAt > now.UnixMilli() {
		minutes := cycleSeconds / 60
		if cycleSeconds%60 != 0 {
			minutes++
		}
		return fmt.Sprintf("Sync approximately every %d min", minutes)
	}
	return googleGroupSyncNextDescription(job, now, location)
}

func (p *Plugin) googleGroupSyncNow(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	channel, appErr := p.googleGroupSyncChannel(args)
	if appErr != nil {
		return nil, appErr
	}
	if channel == nil {
		response.Text = "Run this command in an active public or private team channel."
		return response, nil
	}
	if err := p.requireGoogleSyncChannelMember(channel.Id, args.UserId); err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if message := p.googleGroupChannelMemberPermissionMessage(args.UserId, channel); message != "" {
		response.Text = message
		return response, nil
	}
	actingEmail, err := p.googleGroupActingEmail(args.UserId)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	requesterEmail, err := p.googleGroupMattermostEmail(args.UserId)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	records, err := p.googleGroupSyncRecords()
	if err != nil {
		return nil, model.NewAppError("googleGroupSyncNow", "plugin.google_groups.list", nil, err.Error(), http.StatusInternalServerError)
	}
	plan := googleGroupConfirmation{
		Action: "sync_now", UserID: args.UserId, TeamID: args.TeamId, ChannelID: args.ChannelId,
		TargetChannelID: channel.Id, ActingEmail: actingEmail, RequesterEmail: requesterEmail,
	}
	var introductions []string
	for _, record := range records {
		job := record.Job
		if job.TeamID != args.TeamId || job.ChannelID != channel.Id || job.DeadlineAt <= time.Now().UnixMilli() {
			continue
		}
		snapshot, snapshotEmail, err := p.googleGroupChannelSnapshot(job.GroupEmail, actingEmail)
		if err != nil {
			response.Text = fmt.Sprintf("Could not read Google Group %q; nothing was synced: %s", job.GroupEmail, googleUserFacingError(err))
			return response, nil
		}
		if message := p.googleGroupChannelPermissionMessage(args.UserId, args.TeamId, len(snapshot.Members)); message != "" {
			response.Text = message
			return response, nil
		}
		plan.MemberCount = max(plan.MemberCount, len(snapshot.Members))
		plan.SyncPreviews = append(plan.SyncPreviews, googleGroupSyncPreview{
			Key: record.Key, GroupEmail: job.GroupEmail, RecordHash: googleGroupRecordHash(record.Data),
			SnapshotHash: googleGroupSnapshotHash(snapshot), ActingEmail: snapshotEmail,
		})
		introduction, err := p.googleGroupConfirmationIntroduction(snapshot, "", "")
		if err != nil {
			p.reportError("Filter Google Group members for manual sync preview failed", "group", job.GroupEmail, "error", err)
			response.Text = "Could not check Mattermost accounts for Google Group members; no sync was run."
			return response, nil
		}
		introductions = append(introductions, introduction)
	}
	if len(plan.SyncPreviews) == 0 {
		response.Text = fmt.Sprintf("No active Google Group syncs are configured for ~%s.", channel.Name)
		return response, nil
	}
	introduction := fmt.Sprintf("Sync all active Google Groups configured for `~%s` now?\n\n%s",
		strings.ReplaceAll(channel.Name, "`", "'"), strings.Join(introductions, "\n\n---\n\n"))
	return p.openGoogleGroupConfirmationText(args, plan, introduction)
}

func googleGroupRecordHash(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (p *Plugin) applyGoogleGroupSyncNow(plan googleGroupConfirmation, actingEmail string) (string, error) {
	channel, appErr := p.API.GetChannel(plan.TargetChannelID)
	if appErr != nil {
		return "", fmt.Errorf("load target channel: %s", appErr.Error())
	}
	if channel == nil || channel.DeleteAt != 0 || channel.TeamId != plan.TeamID ||
		(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
		return "", fmt.Errorf("the target channel is no longer active")
	}
	if err := p.requireGoogleSyncChannelMember(channel.Id, plan.UserID); err != nil {
		return "", err
	}
	if message := p.googleGroupChannelMemberPermissionMessage(plan.UserID, channel); message != "" {
		return "", fmt.Errorf("%s", message)
	}
	requesterEmail, err := p.googleGroupMattermostEmail(plan.UserID)
	if err != nil {
		return "", err
	}
	if plan.RequesterEmail != "" && !strings.EqualFold(requesterEmail, plan.RequesterEmail) {
		return "", fmt.Errorf("your Mattermost e-mail changed; run the command again")
	}
	records, err := p.googleGroupSyncRecords()
	if err != nil {
		return "", fmt.Errorf("list Google Group syncs: %w", err)
	}
	active := make(map[string]googleGroupSyncRecord)
	for _, record := range records {
		job := record.Job
		if job.TeamID == plan.TeamID && job.ChannelID == channel.Id && job.DeadlineAt > time.Now().UnixMilli() {
			active[record.Key] = record
		}
	}
	if len(active) != len(plan.SyncPreviews) || len(active) == 0 {
		return "", fmt.Errorf("configured syncs changed or expired; run the command again")
	}
	type pendingSync struct {
		job      googleGroupSync
		snapshot *groupapi.Snapshot
	}
	pending := make([]pendingSync, 0, len(active))
	for _, preview := range plan.SyncPreviews {
		record, ok := active[preview.Key]
		if !ok || googleGroupRecordHash(record.Data) != preview.RecordHash {
			return "", fmt.Errorf("configured syncs changed; run the command again")
		}
		delete(active, preview.Key)
		if err := p.verifyGoogleGroupSyncRequester(record.Job); err != nil {
			return "", fmt.Errorf("could not verify sync creator's access to %q: %s", record.Job.GroupEmail, googleUserFacingError(err))
		}
		snapshot, snapshotEmail, err := p.googleGroupChannelSnapshot(record.Job.GroupEmail, actingEmail)
		if err != nil {
			return "", fmt.Errorf("could not re-check Google Group %q: %s", record.Job.GroupEmail, googleUserFacingError(err))
		}
		expectedEmail := preview.ActingEmail
		if expectedEmail == "" {
			expectedEmail = actingEmail
		}
		if !strings.EqualFold(snapshotEmail, expectedEmail) {
			return "", fmt.Errorf("the delegated Google account changed; run the command again")
		}
		if googleGroupSnapshotHash(snapshot) != preview.SnapshotHash {
			return "", fmt.Errorf("Google Group %q changed after the confirmation was opened; run the command again", record.Job.GroupEmail)
		}
		if message := p.googleGroupChannelPermissionMessage(plan.UserID, plan.TeamID, len(snapshot.Members)); message != "" {
			return "", fmt.Errorf("%s", message)
		}
		pending = append(pending, pendingSync{job: record.Job, snapshot: snapshot})
	}
	if len(active) != 0 {
		return "", fmt.Errorf("configured syncs changed; run the command again")
	}
	for _, item := range pending {
		if item.job.DeadlineAt <= time.Now().UnixMilli() {
			return "", fmt.Errorf("a sync expired during confirmation; run the command again")
		}
	}
	total := 0
	var failures []string
	for _, item := range pending {
		if item.job.DeadlineAt <= time.Now().UnixMilli() {
			failures = append(failures, fmt.Sprintf("%s expired before it could be synced", item.job.GroupEmail))
			continue
		}
		added, syncErr := p.syncGoogleGroupMembers(item.snapshot, item.job, true)
		total += added
		if syncErr != nil {
			p.reportError("Manual Google Group sync failed", "group", item.job.GroupEmail, "channel_id", channel.Id, "error", syncErr)
			failures = append(failures, fmt.Sprintf("%s: %v", item.job.GroupEmail, syncErr))
		}
	}
	accounts := make([]string, 0, len(pending))
	for _, item := range pending {
		accounts = append(accounts, fmt.Sprintf("- `%s`: %s", strings.ReplaceAll(item.job.GroupEmail, "`", "'"), googleGroupSyncAccountDescription(item.job)))
	}
	if len(failures) > 0 {
		return fmt.Sprintf("Manual sync requested by `%s` added %d channel members, but some syncs failed: %s\n\n%s", strings.ReplaceAll(requesterEmail, "`", "'"), total, strings.Join(failures, "; "), strings.Join(accounts, "\n")), nil
	}
	return fmt.Sprintf("Synced %d Google Groups to ~%s at the request of `%s` and added %d channel members. Hourly schedules and deadlines are unchanged.\n\n%s", len(pending), channel.Name, strings.ReplaceAll(requesterEmail, "`", "'"), total, strings.Join(accounts, "\n")), nil
}

func (p *Plugin) googleGroupSyncChannel(args *model.CommandArgs) (*model.Channel, *model.AppError) {
	if args.TeamId == "" || args.ChannelId == "" {
		return nil, nil
	}
	channel, appErr := p.API.GetChannel(args.ChannelId)
	if appErr != nil {
		return nil, appErr
	}
	if channel == nil || channel.DeleteAt != 0 || channel.TeamId != args.TeamId ||
		(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
		return nil, nil
	}
	return channel, nil
}

func (p *Plugin) googleGroupTeamPermissionMessage(userID, teamID string, permission *model.Permission, action string) string {
	if teamID == "" || !p.API.HasPermissionToTeam(userID, teamID, permission) {
		return fmt.Sprintf("You do not have permission to %s members in this team.", action)
	}
	return ""
}

func (p *Plugin) googleGroupChannelMemberPermissionMessage(userID string, channel *model.Channel) string {
	var permission *model.Permission
	switch channel.Type {
	case model.ChannelTypeOpen:
		permission = model.PermissionManagePublicChannelMembers
	case model.ChannelTypePrivate:
		permission = model.PermissionManagePrivateChannelMembers
	default:
		return "You do not have permission to manage members in this channel."
	}
	if !p.API.HasPermissionToChannel(userID, channel.Id, permission) {
		return "You do not have permission to manage members in this channel."
	}
	return ""
}

func (p *Plugin) googleGroupChannelPermissionMessage(userID, teamID string, memberCount int) string {
	config := p.getConfiguration()
	if memberCount > config.GoogleGroupChannelSystemAdminThreshold && !p.API.HasPermissionTo(userID, model.PermissionManageSystem) {
		return fmt.Sprintf("Only system admins can manage Google Groups with more than %d members.", config.GoogleGroupChannelSystemAdminThreshold)
	}
	if memberCount > config.GoogleGroupChannelTeamAdminThreshold && !p.googleGroupTeamAdmin(userID, teamID) {
		return fmt.Sprintf("Only team admins can manage Google Groups with more than %d members.", config.GoogleGroupChannelTeamAdminThreshold)
	}
	return ""
}

func (p *Plugin) googleGroupSyncDeadlinePermissionMessage(userID string, deadline int64, now time.Time) string {
	yearLimit := now.UTC().AddDate(1, 0, 0).Format("2006-01-02")
	if time.UnixMilli(deadline).UTC().Format("2006-01-02") > yearLimit &&
		!p.API.HasPermissionTo(userID, model.PermissionManageSystem) {
		return "Only system admins can add Google Group syncs with a deadline more than one year from today (UTC)."
	}
	return ""
}

func googleGroupSyncAccountDescription(job googleGroupSync) string {
	creator := strings.ReplaceAll(job.CreatedBy, "`", "'")
	account := strings.ReplaceAll(job.RequesterEmail, "`", "'")
	if creator == "" {
		creator = "unknown"
	}
	if account == "" {
		account = "unknown"
	}
	return fmt.Sprintf("created by Mattermost user ID `%s`; sync creator Google account `%s`", creator, account)
}

func (p *Plugin) googleGroupMattermostEmail(userID string) (string, error) {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil {
		return "", fmt.Errorf("load Mattermost user: %s", appErr.Error())
	}
	if user == nil || user.DeleteAt != 0 || strings.TrimSpace(user.Email) == "" {
		return "", fmt.Errorf("your Mattermost account or e-mail is unavailable")
	}
	return strings.TrimSpace(user.Email), nil
}

func (p *Plugin) googleGroupTeamAdmin(userID, teamID string) bool {
	return teamID != "" && (p.API.HasPermissionTo(userID, model.PermissionManageSystem) ||
		p.API.HasPermissionToTeam(userID, teamID, model.PermissionManageTeam))
}

func (p *Plugin) googleGroupActingEmail(userID string) (string, error) {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil {
		return "", fmt.Errorf("load Mattermost user: %s", appErr.Error())
	}
	if user == nil || user.DeleteAt != 0 {
		return "", fmt.Errorf("your Mattermost account is unavailable")
	}
	config := p.getConfiguration()
	if slices.Contains(config.GoogleGroupsSyncAdminUsers, userID) {
		email, ok := p.googleOrganizationEmail(config.GoogleGroupsSyncAdminEmail)
		if !ok {
			return "", fmt.Errorf("configure a valid Google Groups Sync admin e-mail in plugin settings")
		}
		return email, nil
	}
	if email, ok := p.googleOrganizationEmail(user.Email); ok {
		return email, nil
	}
	email, ok := p.googleOrganizationEmail(config.GoogleGroupsSyncFallbackEmail)
	if !ok {
		return "", fmt.Errorf("configure a valid Google Groups Sync fallback account e-mail in plugin settings")
	}
	return email, nil
}

func (p *Plugin) googleGroupOwnActingEmail(userID string) (string, error) {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil {
		return "", fmt.Errorf("load Mattermost user: %s", appErr.Error())
	}
	if user == nil || user.DeleteAt != 0 {
		return "", fmt.Errorf("your Mattermost account is unavailable")
	}
	email, ok := p.googleOrganizationEmail(user.Email)
	if !ok || p.isGoogleFallbackEmail(email) {
		return "", fmt.Errorf("Google Group management requires your own non-fallback account in the configured Google Workspace domain")
	}
	return email, nil
}

func (p *Plugin) isGoogleFallbackEmail(email string) bool {
	fallback := strings.TrimSpace(p.getConfiguration().GoogleGroupsSyncFallbackEmail)
	if email == "" || fallback == "" {
		return false
	}
	normalizedEmail, emailOK := p.googleOrganizationEmail(email)
	normalizedFallback, fallbackOK := p.googleOrganizationEmail(fallback)
	if emailOK && fallbackOK {
		return strings.EqualFold(normalizedEmail, normalizedFallback)
	}
	return strings.EqualFold(strings.TrimSpace(email), fallback)
}

func (p *Plugin) googleOrganizationEmail(email string) (string, bool) {
	email = strings.TrimSpace(email)
	parsed, err := mail.ParseAddress(strings.TrimSpace(email))
	if err != nil || parsed.Address == "" || parsed.Address != email {
		return "", false
	}
	at := strings.LastIndexByte(parsed.Address, '@')
	config := p.getConfiguration()
	domain := strings.TrimSpace(config.GoogleGroupsSyncDomain)
	if at <= 0 || domain == "" {
		return "", false
	}
	addressDomain := parsed.Address[at+1:]
	alternateDomain := strings.TrimSpace(config.GoogleGroupsSyncAlternateDomain)
	if alternateDomain != "" && strings.EqualFold(addressDomain, alternateDomain) {
		return parsed.Address[:at] + "@" + domain, true
	}
	if !strings.EqualFold(addressDomain, domain) {
		return "", false
	}
	return parsed.Address, true
}

func (p *Plugin) googleGroupMattermostUser(email string) (*model.User, *model.AppError) {
	user, appErr := p.API.GetUserByEmail(email)
	if appErr == nil || appErr.StatusCode != http.StatusNotFound {
		return user, appErr
	}
	config := p.getConfiguration()
	domain := strings.TrimSpace(config.GoogleGroupsSyncDomain)
	alternateDomain := strings.TrimSpace(config.GoogleGroupsSyncAlternateDomain)
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || domain == "" || alternateDomain == "" ||
		strings.EqualFold(domain, alternateDomain) || !strings.EqualFold(email[at+1:], domain) {
		return nil, appErr
	}
	return p.API.GetUserByEmail(email[:at] + "@" + alternateDomain)
}

func (p *Plugin) normalizeGoogleGroupEmail(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("specify a Google Group e-mail address or name")
	}
	if !strings.Contains(value, "@") {
		domain := strings.TrimSpace(p.getConfiguration().GoogleGroupsSyncDomain)
		if domain == "" {
			return "", fmt.Errorf("configure the Google Groups Sync organization domain to use a group name without a domain")
		}
		value += "@" + domain
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Address != value || !strings.Contains(value, "@") || strings.ContainsAny(value, " \t\r\n") {
		return "", fmt.Errorf("specify a valid Google Group e-mail address or name")
	}
	return p.resolveGoogleGroupAlias(strings.ToLower(value)), nil
}

// resolveGoogleGroupAlias replaces a group address with its configured alias target, even if the group exists.
func (p *Plugin) resolveGoogleGroupAlias(email string) string {
	for _, alias := range p.getConfiguration().GoogleGroupsAliases {
		source, err := p.googleAliasEmail(alias.Alias)
		if err != nil || source != email {
			continue
		}
		if target, err := p.googleAliasEmail(alias.Group); err == nil {
			return target
		}
	}
	return email
}

type googleGroupAlias struct {
	Alias string `json:"alias"`
	Group string `json:"group"`
}

func validateGoogleGroupAliases(aliases []googleGroupAlias) error {
	p := &Plugin{}
	seen := make(map[string]bool)
	for i, alias := range aliases {
		// Names are validated without the domain so they can be checked before the plugin is configured.
		for _, value := range []string{alias.Alias, alias.Group} {
			value = strings.TrimSpace(value)
			if value == "" || strings.ContainsAny(value, " \t\r\n<>") {
				return fmt.Errorf("entry %d: specify an alias and a group", i+1)
			}
			if strings.Contains(value, "@") {
				if _, err := p.googleAliasEmail(value); err != nil {
					return fmt.Errorf("entry %d: %w", i+1, err)
				}
			}
		}
		key := strings.ToLower(strings.TrimSpace(alias.Alias))
		if seen[key] {
			return fmt.Errorf("entry %d: duplicate alias %s", i+1, alias.Alias)
		}
		seen[key] = true
	}
	return nil
}

func (p *Plugin) googleAliasEmail(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, " \t\r\n<>") {
		return "", fmt.Errorf("specify a group name or address")
	}
	if !strings.Contains(value, "@") {
		domain := strings.TrimSpace(p.getConfiguration().GoogleGroupsSyncDomain)
		if domain == "" {
			return "", fmt.Errorf("configure the organization domain to use a group name without a domain")
		}
		value += "@" + domain
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Address != value {
		return "", fmt.Errorf("specify a valid group name or address")
	}
	return strings.ToLower(value), nil
}

func parseGoogleGroupDeadline(value string, now time.Time) (int64, error) {
	date, err := time.Parse("2006-01-02", value)
	if err != nil || date.Format("2006-01-02") != value {
		return 0, fmt.Errorf("specify the sync deadline as YYYY-MM-DD")
	}
	expiresAt := date.AddDate(0, 0, 1).Add(-time.Millisecond)
	if !expiresAt.After(now) {
		return 0, fmt.Errorf("the sync deadline must be today or a future date")
	}
	return expiresAt.UnixMilli(), nil
}

func (p *Plugin) googleGroupChannelSnapshot(groupEmail, actingEmail string) (*groupapi.Snapshot, string, error) {
	snapshot, err := p.googleGroupSnapshot(groupEmail, actingEmail, true)
	if err == nil {
		return snapshot, actingEmail, nil
	}
	if !googlePermissionDenied(err) {
		return nil, "", err
	}
	if directErr := p.verifyGoogleGroupDirectAccess(groupEmail, actingEmail); directErr != nil {
		return nil, "", fmt.Errorf("verify direct group access: %w", directErr)
	}
	adminEmail, ok := p.googleOrganizationEmail(p.getConfiguration().GoogleGroupsSyncAdminEmail)
	if !ok {
		return nil, "", fmt.Errorf("configure a valid Google Groups Sync admin e-mail to read indirect group membership")
	}
	if strings.EqualFold(actingEmail, adminEmail) {
		return nil, "", err
	}
	snapshot, err = p.googleGroupSnapshot(groupEmail, adminEmail, true)
	if err != nil {
		return nil, "", &googleGroupAccessError{operation: "Could not read group using the configured admin account", err: err}
	}
	return snapshot, adminEmail, nil
}

type googleGroupAccessError struct {
	operation string
	err       error
}

func (e *googleGroupAccessError) Error() string { return e.operation + ": " + e.err.Error() }
func (e *googleGroupAccessError) Unwrap() error { return e.err }

func (p *Plugin) verifyGoogleGroupDirectAccess(groupEmail, actingEmail string) error {
	query := url.Values{"groupKey.id": {groupEmail}}
	var group struct {
		Name string `json:"name"`
	}
	if err := p.googleRequestWithScopes(googleGroupsSyncServiceAccountKey, actingEmail, http.MethodGet,
		googleCloudIdentityURL+"/groups:lookup?"+query.Encode(), nil, &group, googleCloudIdentityReadScope); err != nil {
		return &googleGroupAccessError{operation: "Could not look up group with Cloud Identity", err: err}
	}
	groupID, ok := strings.CutPrefix(group.Name, "groups/")
	if !ok || groupID == "" || strings.ContainsAny(groupID, "/\\?#") {
		return fmt.Errorf("Cloud Identity returned an invalid Google Group resource name")
	}
	var response *struct {
		Memberships []json.RawMessage `json:"memberships"`
	}
	endpoint := googleCloudIdentityURL + "/groups/" + url.PathEscape(groupID) + "/memberships?pageSize=1"
	if err := p.googleRequestWithScopes(googleGroupsSyncServiceAccountKey, actingEmail, http.MethodGet,
		endpoint, nil, &response, googleCloudIdentityReadScope); err != nil {
		return &googleGroupAccessError{operation: "Could not verify direct group access with Cloud Identity", err: err}
	}
	if response == nil {
		return fmt.Errorf("Cloud Identity returned an invalid membership response")
	}
	return nil
}

func (p *Plugin) verifyGoogleGroupSyncRequester(job googleGroupSync) error {
	delegatedEmail, err := p.googleGroupActingEmail(job.CreatedBy)
	if err != nil {
		return err
	}
	expectedEmail := job.ActingEmail
	if job.DelegatedEmail != "" {
		expectedEmail = job.DelegatedEmail
	}
	adminEmail, adminOK := p.googleOrganizationEmail(p.getConfiguration().GoogleGroupsSyncAdminEmail)
	if !strings.EqualFold(delegatedEmail, expectedEmail) && !(adminOK && strings.EqualFold(delegatedEmail, adminEmail)) {
		return fmt.Errorf("the sync creator's delegated Google account changed")
	}
	requesterEmail, err := p.googleGroupOwnActingEmail(job.CreatedBy)
	if err != nil {
		return err
	}
	if job.RequesterEmail != "" && !strings.EqualFold(requesterEmail, job.RequesterEmail) {
		return fmt.Errorf("the sync creator's Google account changed")
	}
	if err := p.verifyGoogleGroupDirectAccess(job.GroupEmail, requesterEmail); err != nil {
		return fmt.Errorf("verify direct group access: %w", err)
	}
	return nil
}

func (p *Plugin) googleGroupSnapshot(groupEmail, actingEmail string, includeDerived bool) (*groupapi.Snapshot, error) {
	if !includeDerived {
		return p.googleCloudIdentityGroupSnapshot(groupEmail, actingEmail)
	}

	return p.googleDirectoryGroupSnapshot(groupEmail, actingEmail, true)
}

func (p *Plugin) googleDirectoryGroupSnapshot(groupEmail, actingEmail string, includeDerived bool) (*groupapi.Snapshot, error) {
	return groupapi.DirectorySnapshot(func(endpoint string, result any) error {
		return p.googleRequest(googleGroupsSyncServiceAccountKey, actingEmail, http.MethodGet, endpoint, nil, result)
	}, googleDirectoryURL, groupEmail, includeDerived)
}

func (p *Plugin) googleCloudIdentityGroupSnapshot(groupEmail, actingEmail string) (*groupapi.Snapshot, error) {
	return groupapi.CloudIdentitySnapshot(func(endpoint string, result any) error {
		return p.googleRequestWithScopes(googleGroupsSyncServiceAccountKey, actingEmail, http.MethodGet, endpoint, nil, result, googleCloudIdentityReadScope)
	}, groupEmail)
}

func googleGroupName(group groupapi.Group) string {
	if strings.TrimSpace(group.Name) != "" {
		return group.Name
	}
	return group.Email
}

func (p *Plugin) googleGroupMember(members []groupapi.Member, email string) (groupapi.Member, bool) {
	normalizedEmail, ok := p.googleOrganizationEmail(email)
	if !ok {
		normalizedEmail = strings.TrimSpace(email)
	}
	for _, member := range members {
		memberEmail, ok := p.googleOrganizationEmail(member.Email)
		if !ok {
			memberEmail = strings.TrimSpace(member.Email)
		}
		if strings.EqualFold(member.Type, "USER") && strings.EqualFold(memberEmail, normalizedEmail) {
			return member, true
		}
	}
	return groupapi.Member{}, false
}

func googleCloudIdentityGroupMembershipsEndpoint(groupResourceName string) (string, error) {
	groupID, ok := strings.CutPrefix(groupResourceName, "groups/")
	if !ok || groupID == "" || strings.ContainsAny(groupID, "/\\?#") {
		return "", fmt.Errorf("Cloud Identity returned an invalid Google Group resource name")
	}
	return googleCloudIdentityURL + "/" + groupResourceName + "/memberships", nil
}

func (p *Plugin) googleCloudIdentityMembershipOperation(adminEmail, method, endpoint string, payload interface{}) error {
	var operation struct {
		Name  string `json:"name"`
		Done  bool   `json:"done"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := p.googleRequestWithScopes(googleGroupsSyncServiceAccountKey, adminEmail, method,
		endpoint, payload, &operation, googleCloudIdentityWriteScope); err != nil {
		return err
	}
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	pollInterval := time.NewTimer(250 * time.Millisecond)
	defer pollInterval.Stop()
	for {
		if operation.Done {
			if operation.Error != nil {
				return fmt.Errorf("Cloud Identity operation failed (%d): %s", operation.Error.Code, operation.Error.Message)
			}
			return nil
		}
		operationID, ok := strings.CutPrefix(operation.Name, "operations/")
		if !ok || operationID == "" || strings.ContainsAny(operationID, "/\\?#") {
			return fmt.Errorf("Cloud Identity returned an invalid operation resource name")
		}

		select {
		case <-pollInterval.C:
			pollInterval.Reset(250 * time.Millisecond)
		case <-deadline.C:
			return fmt.Errorf("Cloud Identity operation did not complete within 30 seconds")
		}
		operationEndpoint := googleCloudIdentityURL + "/operations/" + url.PathEscape(operationID)
		if err := p.googleRequestWithScopes(googleGroupsSyncServiceAccountKey, adminEmail, http.MethodGet,
			operationEndpoint, nil, &operation, googleCloudIdentityWriteScope); err != nil {
			return fmt.Errorf("check Cloud Identity operation: %w", err)
		}
	}
}

func googleGroupSnapshotHash(snapshot *groupapi.Snapshot) string {
	data, _ := json.Marshal(struct {
		Group   groupapi.Group
		Members []groupapi.Member
	}{snapshot.Group, snapshot.Members})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (p *Plugin) googleGroupConfirmationIntroduction(snapshot *groupapi.Snapshot, channelName, action string) (string, error) {
	members := make([]groupapi.Member, 0, len(snapshot.Members))
	omittedSubgroups := 0
	for _, member := range snapshot.Members {
		if member.Email == "" {
			continue
		}
		if !strings.EqualFold(member.Type, "GROUP") {
			members = append(members, member)
			continue
		}
		user, appErr := p.googleGroupMattermostUser(member.Email)
		if appErr != nil && appErr.StatusCode != http.StatusNotFound {
			return "", fmt.Errorf("Mattermost user lookup failed: %s", appErr.Error())
		}
		if user != nil {
			members = append(members, member)
		} else {
			omittedSubgroups++
		}
	}
	return formatGoogleGroupConfirmationIntroduction(snapshot, channelName, action, members, omittedSubgroups), nil
}

func formatGoogleGroupConfirmationIntroduction(snapshot *groupapi.Snapshot, channelName, action string, displayMembers []groupapi.Member, omittedSubgroups int) string {
	members := make([]string, 0, 5)
	sortedMembers := slices.Clone(displayMembers)
	groupapi.SortMembers(sortedMembers)
	for _, member := range sortedMembers {
		if member.Email == "" {
			continue
		}
		members = append(members, "- `"+strings.ReplaceAll(member.Email, "`", "'")+"`")
		if len(members) == 5 {
			break
		}
	}
	if len(members) == 0 {
		if len(snapshot.Members) == 0 {
			members = append(members, "- _No members_")
		} else {
			members = append(members, "- _No reportable members_")
		}
	}
	if omittedSubgroups > 0 {
		if omittedSubgroups == 1 {
			members = append(members, "- (and a subgroup)")
		} else {
			members = append(members, "- (and some subgroups)")
		}
	}
	introduction := "> **Google Group details**"
	if name := googleGroupName(snapshot.Group); !strings.EqualFold(name, snapshot.Group.Email) {
		introduction += "\n>\n> **Group:** `" + strings.ReplaceAll(name, "`", "'") + "`"
	}
	if description := strings.TrimSpace(snapshot.Group.Description); description != "" {
		introduction += "\n>\n> **Description:** " + strings.Join(strings.Fields(strings.ReplaceAll(description, "`", "'")), " ")
	}
	introduction += fmt.Sprintf(
		"\n>\n> **Address:** `%s`\n>\n> **Members:** %d\n>\n> **First five alphabetically:**\n> %s",
		strings.ReplaceAll(snapshot.Group.Email, "`", "'"), len(snapshot.Members), strings.Join(members, "\n> "),
	)
	if channelName != "" {
		introduction += "\n>\n> **Channel:** `~" + strings.ReplaceAll(channelName, "`", "'") + "`"
	}
	if action != "" {
		introduction = action + "\n\n" + introduction
	}
	return introduction
}

func googleGroupSyncKey(teamID, channelID, groupEmail string) string {
	hash := sha256.Sum256([]byte(strings.ToLower(groupEmail)))
	return googleGroupSyncPrefix + teamID + "_" + channelID + "_" + fmt.Sprintf("%x", hash[:12])
}
