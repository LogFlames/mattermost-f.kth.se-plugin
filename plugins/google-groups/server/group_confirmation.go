package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/httputil"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/groupapi"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

func (p *Plugin) openGoogleGroupConfirmation(args *model.CommandArgs, plan googleGroupConfirmation, snapshot *groupapi.Snapshot, channelName, action string) (*model.CommandResponse, *model.AppError) {
	if plan.Action != "manage_add" && plan.Action != "manage_remove" {
		plan.MemberCount = len(snapshot.Members)
	}
	introduction, err := p.googleGroupConfirmationIntroduction(snapshot, channelName, action)
	if err != nil {
		p.reportError("Filter Google Group members for confirmation failed", "group", snapshot.Group.Email, "error", err)
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         "Could not check Mattermost accounts for Google Group members; no changes were made.",
		}, nil
	}
	return p.openGoogleGroupConfirmationText(args, plan, introduction)
}

func (p *Plugin) openGoogleGroupConfirmationText(args *model.CommandArgs, plan googleGroupConfirmation, introduction string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	if args.TriggerId == "" {
		response.Text = "Mattermost did not provide a confirmation trigger. Please retry the command."
		return response, nil
	}
	if plan.Action != "sync_remove" {
		requesterEmail := plan.RequesterEmail
		if requesterEmail == "" {
			var err error
			requesterEmail, err = p.googleGroupMattermostEmail(args.UserId)
			if err != nil {
				response.Text = err.Error()
				return response, nil
			}
		}
		account := "`" + strings.ReplaceAll(requesterEmail, "`", "'") + "`"
		if p.isGoogleFallbackEmail(plan.ActingEmail) {
			account = "an external account"
		}
		introduction += "\n\nYou are performing this action as " + account
	}
	id := model.NewId()
	plan.ExpiresAt = time.Now().Add(5 * time.Minute).UnixMilli()
	data, err := json.Marshal(plan)
	if err != nil {
		return nil, model.NewAppError("openGoogleGroupConfirmation", "plugin.google_groups.confirmation", nil, err.Error(), http.StatusInternalServerError)
	}
	if appErr := p.API.KVSetWithExpiry(googleGroupConfirmationPrefix+id, data, 300); appErr != nil {
		return nil, appErr
	}
	dialog := model.OpenDialogRequest{
		TriggerId: args.TriggerId,
		URL:       "/plugins/" + p.API.GetPluginID() + "/google-groups/confirm",
		Dialog: model.Dialog{
			CallbackId:       googleGroupConfirmationID,
			Title:            "Confirm /google group",
			IntroductionText: introduction,
			SubmitLabel:      "Confirm",
			Elements: []model.DialogElement{{
				DisplayName: "Account permission:",
				Name:        "confirm",
				Type:        "radio",
				Default:     "ok",
				Options: []*model.PostActionOptions{{
					Text:  "OK. You can perform this operation.",
					Value: "ok",
				}},
			}},
			NotifyOnCancel: true,
			State:          id,
		},
	}
	if err := dialog.IsValid(); err != nil {
		if deleteErr := p.API.KVDelete(googleGroupConfirmationPrefix + id); deleteErr != nil {
			p.reportError("Delete invalid Google Group confirmation failed", "error", deleteErr)
		}
		return nil, model.NewAppError("openGoogleGroupConfirmation", "plugin.google_groups.dialog", nil, err.Error(), http.StatusInternalServerError)
	}
	if appErr := p.API.OpenInteractiveDialog(dialog); appErr != nil {
		if deleteErr := p.API.KVDelete(googleGroupConfirmationPrefix + id); deleteErr != nil {
			p.reportError("Delete unopened Google Group confirmation failed", "error", deleteErr)
		}
		return nil, appErr
	}
	response.Text = "Review and confirm the `/google group` action in the dialog."
	return response, nil
}

func (p *Plugin) serveGoogleGroupConfirmation(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(model.SubmitDialogResponse{Error: message})
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	var submission model.SubmitDialogRequest
	if err := httputil.DecodeStrict(http.MaxBytesReader(w, r.Body, 64<<10), &submission); err != nil {
		fail(http.StatusBadRequest, "Invalid confirmation submission.")
		return
	}
	if submission.CallbackId != googleGroupConfirmationID || !model.IsValidId(submission.State) {
		fail(http.StatusBadRequest, "Invalid or expired confirmation.")
		return
	}
	key := googleGroupConfirmationPrefix + submission.State
	data, appErr := p.API.KVGet(key)
	if appErr != nil {
		fail(http.StatusInternalServerError, "Could not load the confirmation.")
		return
	}
	var plan googleGroupConfirmation
	if len(data) == 0 || json.Unmarshal(data, &plan) != nil || time.Now().UnixMilli() >= plan.ExpiresAt {
		fail(http.StatusConflict, "This confirmation expired. Run the command again.")
		return
	}
	if r.Header.Get("Mattermost-User-Id") != plan.UserID || submission.UserId != plan.UserID || submission.TeamId != plan.TeamID || submission.ChannelId != plan.ChannelID {
		fail(http.StatusForbidden, "This confirmation belongs to another user or channel.")
		return
	}
	config := p.getConfiguration()
	management := plan.Action == "manage_add" || plan.Action == "manage_remove"
	if (management && !config.GroupManagementEnabled) || (!management && !config.ChannelSyncEnabled) {
		fail(http.StatusServiceUnavailable, "This Google Groups feature is disabled.")
		return
	}
	if plan.Action == "member_add" || plan.Action == "member_remove" {
		fail(http.StatusConflict, "Google Group membership commands are no longer available.")
		return
	}
	if submission.Cancelled {
		if err := p.API.KVDelete(key); err != nil {
			fail(http.StatusInternalServerError, "Could not cancel the confirmation.")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "Cancelled."})
		return
	}
	if confirmation, ok := submission.Submission["confirm"].(string); !ok || confirmation != "ok" {
		_ = json.NewEncoder(w).Encode(model.SubmitDialogResponse{Errors: map[string]string{
			"confirm": "Select OK to confirm the operation.",
		}})
		return
	}
	consumed, consumeErr := p.API.KVSetWithOptions(key, nil, model.PluginKVSetOptions{Atomic: true, OldValue: data})
	if consumeErr != nil {
		fail(http.StatusInternalServerError, "Could not consume the confirmation.")
		return
	}
	if !consumed {
		fail(http.StatusConflict, "This confirmation was already used. Run the command again.")
		return
	}
	message, err := p.applyGoogleGroupConfirmation(plan)
	if err != nil {
		p.auditConfirmation(plan, "failed or was incomplete")
		fail(http.StatusOK, err.Error())
		return
	}
	outcome := "completed"
	if strings.Contains(strings.ToLower(message), "but some") || strings.Contains(strings.ToLower(message), "some members could not") || strings.Contains(strings.ToLower(message), "failed") {
		outcome = "completed with errors"
	}
	p.auditConfirmation(plan, outcome)
	if post := p.API.SendEphemeralPost(submission.UserId, &model.Post{
		UserId: p.pluginBot.UserId, ChannelId: submission.ChannelId, Message: message,
	}); post == nil {
		p.reportError("Could not report Google Group confirmation result", "user_id", submission.UserId)
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"text": message})
}

// lockGoogleGroupOperations serializes confirmed operations with the sync
// workers, waiting at most two minutes.
func (p *Plugin) lockGoogleGroupOperations(ctx context.Context) (func(), error) {
	lock, err := cluster.NewMutex(p.API, "google_groups_sync")
	if err != nil {
		return nil, fmt.Errorf("could not lock Google Group operations: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := lock.LockWithContext(ctx); err != nil {
		return nil, fmt.Errorf("Google Group operations are busy; retry the command: %w", err)
	}
	return lock.Unlock, nil
}

func (p *Plugin) applyGoogleGroupConfirmation(plan googleGroupConfirmation) (string, error) {
	unlock, err := p.lockGoogleGroupOperations(context.Background())
	if err != nil {
		return "", err
	}
	defer unlock()

	if !p.googleGroupActionEnabled(plan.Action) {
		return "", fmt.Errorf("this Google Groups feature is disabled")
	}
	if plan.Action == "team_scheduled_remove" || plan.Action == "team_removal_cancel" || plan.Action == "team_removal_include" {
		return p.applyTeamRemovalConfirmation(plan)
	}
	if plan.Action == "sync_remove" {
		return p.applyGoogleGroupSyncRemove(plan)
	}
	if (plan.Action == "sync_add" || plan.Action == "sync_now" ||
		plan.Action == "team_add" || plan.Action == "team_remove") &&
		!p.googleGroupTeamAdmin(plan.UserID, plan.TeamID) {
		return "", fmt.Errorf("only system or team admins can manage Google Group syncs")
	}
	if plan.Action == "team_add" || (plan.Action == "sync_add" && (plan.TargetTeam || plan.AlsoInviteToTeam)) {
		if message := p.googleGroupTeamPermissionMessage(plan.UserID, plan.TeamID, model.PermissionAddUserToTeam, "add"); message != "" {
			return "", fmt.Errorf("%s", message)
		}
	}
	if plan.Action == "team_remove" {
		if message := p.googleGroupTeamPermissionMessage(plan.UserID, plan.TeamID, model.PermissionRemoveUserFromTeam, "remove"); message != "" {
			return "", fmt.Errorf("%s", message)
		}
	}
	var actingEmail string
	if plan.Action == "manage_add" || plan.Action == "manage_remove" {
		actingEmail, err = p.googleGroupOwnActingEmail(plan.UserID)
	} else {
		actingEmail, err = p.googleGroupActingEmail(plan.UserID)
	}
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(actingEmail, plan.ActingEmail) {
		return "", fmt.Errorf("the delegated Google account changed; run the command again")
	}
	if plan.Action == "manage_remove" && (plan.MemberUserID == plan.UserID || strings.EqualFold(plan.MemberEmail, actingEmail)) {
		return "", fmt.Errorf("you cannot remove yourself from a Google Group")
	}
	if plan.Action == "sync_now" {
		return p.applyGoogleGroupSyncNow(plan, actingEmail)
	}
	var snapshot *groupapi.Snapshot
	snapshotEmail := actingEmail
	if plan.Action == "sync_add" || plan.Action == "channel_add" ||
		plan.Action == "channel_remove" || plan.Action == "team_add" || plan.Action == "team_remove" {
		snapshot, snapshotEmail, err = p.googleGroupChannelSnapshot(plan.GroupEmail, actingEmail)
	} else {
		snapshot, err = p.googleGroupSnapshot(plan.GroupEmail, actingEmail, false)
	}
	if err != nil {
		return "", fmt.Errorf("could not re-check Google Group %q: %s", plan.GroupEmail, googleUserFacingError(err))
	}
	expectedSnapshotEmail := plan.SnapshotEmail
	if expectedSnapshotEmail == "" {
		expectedSnapshotEmail = actingEmail
	}
	if !strings.EqualFold(snapshotEmail, expectedSnapshotEmail) {
		return "", fmt.Errorf("the delegated Google account changed; run the command again")
	}
	if googleGroupSnapshotHash(snapshot) != plan.SnapshotHash {
		return "", fmt.Errorf("Google Group membership changed after the confirmation was opened; run the command again")
	}

	switch plan.Action {
	case "channel_add", "channel_remove":
		if message := p.googleGroupChannelPermissionMessage(plan.UserID, plan.TeamID, len(snapshot.Members)); message != "" {
			return "", fmt.Errorf("%s", message)
		}
		channel, appErr := p.googleGroupSyncChannel(&model.CommandArgs{TeamId: plan.TeamID, ChannelId: plan.ChannelID})
		if appErr != nil {
			return "", fmt.Errorf("load channel: %s", appErr.Error())
		}
		if channel == nil {
			return "", fmt.Errorf("the target channel is no longer active")
		}
		if err := p.requireGoogleSyncChannelMember(channel.Id, plan.UserID); err != nil {
			return "", err
		}
		if message := p.googleGroupChannelMemberPermissionMessage(plan.UserID, channel); message != "" {
			return "", fmt.Errorf("%s", message)
		}
		if plan.Action == "channel_add" {
			added, err := p.syncGoogleGroupMembers(snapshot, googleGroupSync{TeamID: plan.TeamID, ChannelID: channel.Id}, false)
			if err != nil {
				return fmt.Sprintf("Added %d channel members, but some could not be added: %v", added, err), nil
			}
			return fmt.Sprintf("Added %d members of %s to ~%s. No sync was configured.", added, snapshot.Group.Email, channel.Name), nil
		}
		removed, err := p.removeGoogleGroupChannelMembers(snapshot, channel.Id, plan.UserID)
		if err != nil {
			return fmt.Sprintf("Removed %d channel members, but some could not be removed: %v", removed, err), nil
		}
		return fmt.Sprintf("Removed %d members of %s from ~%s. Active syncs may add them again.", removed, snapshot.Group.Email, channel.Name), nil
	case "team_add", "team_remove":
		if message := p.googleGroupChannelPermissionMessage(plan.UserID, plan.TeamID, len(snapshot.Members)); message != "" {
			return "", fmt.Errorf("%s", message)
		}
		channel, appErr := p.googleGroupSyncChannel(&model.CommandArgs{TeamId: plan.TeamID, ChannelId: plan.ChannelID})
		if appErr != nil {
			return "", fmt.Errorf("load channel: %s", appErr.Error())
		}
		if channel == nil {
			return "", fmt.Errorf("the target channel is no longer active")
		}
		if err := p.requireGoogleSyncChannelMember(channel.Id, plan.UserID); err != nil {
			return "", err
		}
		team, appErr := p.API.GetTeam(plan.TeamID)
		if appErr != nil {
			return "", fmt.Errorf("load team: %s", appErr.Error())
		}
		if team == nil || team.DeleteAt != 0 {
			return "", fmt.Errorf("the target team is no longer active")
		}
		if plan.Action == "team_add" {
			added, err := p.syncGoogleGroupTeamMembers(snapshot, team.Id)
			if err != nil {
				return fmt.Sprintf("Added %d team members, but some could not be added: %v", added, err), nil
			}
			return fmt.Sprintf("Added %d members of %s to team %s.", added, snapshot.Group.Email, team.DisplayName), nil
		}
		removed, err := p.removeGoogleGroupTeamMembers(snapshot, team.Id, plan.UserID)
		if err != nil {
			return fmt.Sprintf("Removed %d team members, but some could not be removed: %v", removed, err), nil
		}
		return fmt.Sprintf("Removed %d members of %s from team %s. Active syncs may add them again.", removed, snapshot.Group.Email, team.DisplayName), nil
	case "sync_add":
		return p.applyGoogleGroupSyncAdd(plan, snapshot, snapshotEmail, actingEmail)
	case "manage_add", "manage_remove":
		target, appErr := p.API.GetUser(plan.MemberUserID)
		if appErr != nil {
			return "", fmt.Errorf("load selected Mattermost user: %s", appErr.Error())
		}
		targetEmail, targetEmailOK := "", false
		if target != nil {
			targetEmail, targetEmailOK = p.googleOrganizationEmail(target.Email)
		}
		if target == nil || target.DeleteAt != 0 || target.IsBot || target.Id != plan.MemberUserID ||
			!targetEmailOK || !strings.EqualFold(targetEmail, plan.MemberEmail) {
			return "", fmt.Errorf("the selected Mattermost user or their e-mail changed; run the command again")
		}
		if _, ok := p.googleOrganizationEmail(plan.MemberEmail); !ok || p.isGoogleFallbackEmail(plan.MemberEmail) {
			return "", fmt.Errorf("only a non-fallback account in the configured domain can be added to or removed from Google Groups")
		}
		groupMember, isMember := p.googleGroupMember(snapshot.Members, plan.MemberEmail)
		if plan.Action == "manage_add" {
			if isMember {
				return fmt.Sprintf("%s is already a member of %s.", plan.MemberEmail, googleGroupName(snapshot.Group)), nil
			}
			var googleUser googleDirectoryUser
			userURL := googleDirectoryURL + "/users/" + url.PathEscape(plan.MemberEmail) + "?viewType=domain_public&projection=basic"
			if err := p.googleRequest(googleGroupsSyncServiceAccountKey, actingEmail, http.MethodGet, userURL, nil, &googleUser); err != nil {
				return "", fmt.Errorf("verify that %s is a Google user before adding it: %s", plan.MemberEmail, googleUserFacingError(err))
			}
			_, validEmail := p.googleOrganizationEmail(googleUser.PrimaryEmail)
			if googleUser.ID == "" || !validEmail || p.isGoogleFallbackEmail(googleUser.PrimaryEmail) {
				return "", fmt.Errorf("Google did not identify %s as an eligible organization user", plan.MemberEmail)
			}
			payload := map[string]interface{}{
				"preferredMemberKey": map[string]string{"id": googleUser.PrimaryEmail},
				"roles":              []map[string]string{{"name": "MEMBER"}},
			}
			endpoint, err := googleCloudIdentityGroupMembershipsEndpoint(snapshot.Group.ResourceName)
			if err != nil {
				return "", err
			}
			if !p.googleGroupActionEnabled(plan.Action) {
				return "", fmt.Errorf("this Google Groups feature is disabled")
			}
			if err := p.googleCloudIdentityMembershipOperation(actingEmail, http.MethodPost, endpoint, payload); err != nil {
				return "", fmt.Errorf("Google denied adding %s to %s: %s", plan.MemberEmail, snapshot.Group.Email, googleUserFacingError(err))
			}
			return fmt.Sprintf("Added %s to Google Group %s.", plan.MemberEmail, snapshot.Group.Email), nil
		}
		if !isMember {
			return fmt.Sprintf("%s is no longer a member of %s.", plan.MemberEmail, googleGroupName(snapshot.Group)), nil
		}
		var actor, member googleDirectoryUser
		for _, lookup := range []struct {
			email string
			user  *googleDirectoryUser
		}{{actingEmail, &actor}, {plan.MemberEmail, &member}} {
			endpoint := googleDirectoryURL + "/users/" + url.PathEscape(lookup.email) + "?viewType=domain_public&projection=basic"
			if err := p.googleRequest(googleGroupsSyncServiceAccountKey, actingEmail, http.MethodGet, endpoint, nil, lookup.user); err != nil {
				return "", fmt.Errorf("verify Google account %q before removal: %s", lookup.email, googleUserFacingError(err))
			}
			if lookup.user.ID == "" {
				return "", fmt.Errorf("Google did not identify account %q; cannot safely remove group member", lookup.email)
			}
		}
		if actor.ID == member.ID {
			return "", fmt.Errorf("you cannot remove yourself from a Google Group")
		}
		prefix := snapshot.Group.ResourceName + "/memberships/"
		membershipID := strings.TrimPrefix(groupMember.Name, prefix)
		if !strings.HasPrefix(groupMember.Name, prefix) || membershipID == "" || strings.ContainsAny(membershipID, "/\\?#") {
			return "", fmt.Errorf("Cloud Identity returned an invalid group membership resource name")
		}
		endpoint := googleCloudIdentityURL + "/" + groupMember.Name
		if !p.googleGroupActionEnabled(plan.Action) {
			return "", fmt.Errorf("this Google Groups feature is disabled")
		}
		if err := p.googleCloudIdentityMembershipOperation(actingEmail, http.MethodDelete, endpoint, nil); err != nil {
			return "", fmt.Errorf("Google denied removing %s from %s: %s", plan.MemberEmail, snapshot.Group.Email, googleUserFacingError(err))
		}
		return fmt.Sprintf("Removed %s from Google Group %s.", plan.MemberEmail, snapshot.Group.Email), nil
	default:
		return "", fmt.Errorf("unknown Google Group action")
	}
}

func (p *Plugin) googleGroupActionEnabled(action string) bool {
	config := p.getConfiguration()
	if action == "manage_add" || action == "manage_remove" {
		return config.GroupManagementEnabled
	}
	return config.ChannelSyncEnabled
}

func (p *Plugin) applyGoogleGroupSyncRemove(plan googleGroupConfirmation) (string, error) {
	channel, appErr := p.googleGroupSyncChannel(&model.CommandArgs{TeamId: plan.TeamID, ChannelId: plan.ChannelID})
	if appErr != nil {
		return "", fmt.Errorf("load channel: %s", appErr.Error())
	}
	if channel == nil {
		return "", fmt.Errorf("the target channel is no longer active")
	}
	if err := p.requireGoogleSyncChannelMember(channel.Id, plan.UserID); err != nil {
		return "", err
	}

	recordChannelID := plan.ChannelID
	target := "channel"
	if plan.TargetTeam {
		recordChannelID = ""
		target = "team"
	}
	key := googleGroupSyncKey(plan.TeamID, recordChannelID, plan.GroupEmail)
	data, appErr := p.API.KVGet(key)
	if appErr != nil {
		return "", fmt.Errorf("load sync settings: %s", appErr.Error())
	}
	if len(data) == 0 {
		return "", fmt.Errorf("this Google Group sync was already removed")
	}
	if plan.SyncRecordHash == "" || googleGroupRecordHash(data) != plan.SyncRecordHash {
		return "", fmt.Errorf("this Google Group sync changed after the confirmation was opened; run the command again")
	}
	var job googleGroupSync
	if err := json.Unmarshal(data, &job); err != nil {
		return "", fmt.Errorf("decode sync settings: %w", err)
	}
	if job.TeamID != plan.TeamID || job.ChannelID != recordChannelID || !strings.EqualFold(job.GroupEmail, plan.GroupEmail) {
		return "", fmt.Errorf("sync settings no longer match the confirmation; run the command again")
	}
	if (job.CreatedBy == "" || job.CreatedBy != plan.UserID) && !p.googleGroupTeamAdmin(plan.UserID, plan.TeamID) {
		return "", fmt.Errorf("only the sync creator or a system/team admin can stop this Google Group sync")
	}
	if !p.googleGroupActionEnabled(plan.Action) {
		return "", fmt.Errorf("this Google Groups feature is disabled")
	}
	if appErr := p.API.KVDelete(key); appErr != nil {
		return "", fmt.Errorf("remove sync settings: %s", appErr.Error())
	}
	return fmt.Sprintf("Stopped syncing %s to the %s (%s). Existing members were not removed.", plan.GroupEmail, target, googleGroupSyncAccountDescription(job)), nil
}

func (p *Plugin) applyGoogleGroupSyncAdd(plan googleGroupConfirmation, snapshot *groupapi.Snapshot, snapshotEmail, actingEmail string) (string, error) {
	if message := p.googleGroupChannelPermissionMessage(plan.UserID, plan.TeamID, len(snapshot.Members)); message != "" {
		return "", fmt.Errorf("%s", message)
	}
	if message := p.googleGroupSyncDeadlinePermissionMessage(plan.UserID, plan.DeadlineAt, time.Now()); message != "" {
		return "", fmt.Errorf("%s", message)
	}
	if time.Now().UnixMilli() >= plan.DeadlineAt {
		return "", fmt.Errorf("the sync deadline has passed; run the command again with a future date")
	}
	channel, appErr := p.googleGroupSyncChannel(&model.CommandArgs{TeamId: plan.TeamID, ChannelId: plan.ChannelID})
	if appErr != nil {
		return "", fmt.Errorf("load channel: %s", appErr.Error())
	}
	if channel == nil {
		return "", fmt.Errorf("the target channel is no longer active")
	}
	if err := p.requireGoogleSyncChannelMember(plan.ChannelID, plan.UserID); err != nil {
		return "", err
	}
	if !plan.TargetTeam {
		if message := p.googleGroupChannelMemberPermissionMessage(plan.UserID, channel); message != "" {
			return "", fmt.Errorf("%s", message)
		}
	}
	if plan.TargetTeam || plan.AlsoInviteToTeam {
		if message := p.googleGroupTeamPermissionMessage(plan.UserID, plan.TeamID, model.PermissionAddUserToTeam, "add"); message != "" {
			return "", fmt.Errorf("%s", message)
		}
		team, appErr := p.API.GetTeam(plan.TeamID)
		if appErr != nil {
			return "", fmt.Errorf("load team: %s", appErr.Error())
		}
		if team == nil || team.DeleteAt != 0 {
			return "", fmt.Errorf("the target team is no longer active")
		}
	}
	requesterEmail, err := p.googleGroupOwnActingEmail(plan.UserID)
	if err != nil {
		return "", fmt.Errorf("could not identify sync creator's Google account: %w", err)
	}
	if plan.RequesterEmail != "" && !strings.EqualFold(requesterEmail, plan.RequesterEmail) {
		return "", fmt.Errorf("the sync creator's Google account changed; run the command again")
	}

	type targetSync struct {
		key         string
		job         googleGroupSync
		initialData []byte
	}
	newSyncs := make([]targetSync, 0, 2)
	baseJob := googleGroupSync{
		GroupEmail: snapshot.Group.Email, GroupName: googleGroupName(snapshot.Group),
		TeamID: plan.TeamID, CreatedBy: plan.UserID, RequesterEmail: requesterEmail,
		ActingEmail: snapshotEmail, DelegatedEmail: actingEmail, DeadlineAt: plan.DeadlineAt,
		AdminFallback: !strings.EqualFold(snapshotEmail, actingEmail),
	}
	if plan.TargetTeam || plan.AlsoInviteToTeam {
		teamJob := baseJob
		newSyncs = append(newSyncs, targetSync{
			key: googleGroupSyncKey(plan.TeamID, "", plan.GroupEmail),
			job: teamJob,
		})
	}
	if !plan.TargetTeam {
		channelJob := baseJob
		channelJob.ChannelID = plan.ChannelID
		newSyncs = append(newSyncs, targetSync{
			key: googleGroupSyncKey(plan.TeamID, plan.ChannelID, plan.GroupEmail),
			job: channelJob,
		})
	}
	for _, target := range newSyncs {
		if err := p.verifyGoogleGroupSyncRequester(target.job); err != nil {
			return "", fmt.Errorf("could not verify sync creator's access: %s", googleUserFacingError(err))
		}
		oldData, appErr := p.API.KVGet(target.key)
		if appErr != nil {
			return "", fmt.Errorf("check existing sync: %s", appErr.Error())
		}
		if len(oldData) != 0 {
			return "", fmt.Errorf("this group already has a sync configured for that target")
		}
	}

	savedKeys := make([]string, 0, len(newSyncs))
	for index := range newSyncs {
		target := &newSyncs[index]
		data, err := json.Marshal(target.job)
		if err != nil {
			return "", fmt.Errorf("encode sync settings: %w", err)
		}
		if !p.googleGroupActionEnabled(plan.Action) {
			for _, key := range savedKeys {
				if deleteErr := p.API.KVDelete(key); deleteErr != nil {
					p.reportError("Rollback partial Google Group sync setup failed", "key", key, "error", deleteErr)
				}
			}
			return "", fmt.Errorf("this Google Groups feature is disabled; sync setup was stopped")
		}
		if appErr := p.API.KVSet(target.key, data); appErr != nil {
			for _, key := range savedKeys {
				if deleteErr := p.API.KVDelete(key); deleteErr != nil {
					p.reportError("Rollback partial Google Group sync setup failed", "key", key, "error", deleteErr)
				}
			}
			return "", fmt.Errorf("save sync settings: %s", appErr.Error())
		}
		target.initialData = data
		savedKeys = append(savedKeys, target.key)
	}
	defer p.wakeGoogleGroupSync()

	var failures []string
	teamAdded, channelAdded := 0, 0
	for index := range newSyncs {
		target := &newSyncs[index]
		if target.job.ChannelID == "" {
			teamAdded, err = p.syncGoogleGroupTeamMembersUntil(snapshot, target.job, false)
		} else {
			channelAdded, err = p.syncGoogleGroupMembers(snapshot, target.job, false)
		}
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s sync: %v", syncTargetLabel(target.job), err))
			p.reportError("Initial Google Group sync completed with errors",
				"group", target.job.GroupEmail, "team_id", target.job.TeamID, "channel_id", target.job.ChannelID, "error", err)
			continue
		}
		target.job.LastSyncedAt = time.Now().UnixMilli()
		updated, marshalErr := json.Marshal(target.job)
		if marshalErr != nil {
			return "", fmt.Errorf("encode sync status: %w", marshalErr)
		}
		saved, appErr := p.API.KVSetWithOptions(target.key, updated, model.PluginKVSetOptions{Atomic: true, OldValue: target.initialData})
		if appErr != nil || !saved {
			if appErr != nil {
				return "", fmt.Errorf("members were added but the sync status could not be saved: %s", appErr.Error())
			}
			return "", fmt.Errorf("members were added but the sync status changed concurrently; the sync may retry")
		}
	}

	message := fmt.Sprintf("Sync configured for %s until %s UTC (%s).",
		snapshot.Group.Email, time.UnixMilli(plan.DeadlineAt).UTC().Format("2006-01-02"), googleGroupSyncAccountDescription(baseJob))
	if plan.TargetTeam {
		message += fmt.Sprintf(" Added %d team members.", teamAdded)
	} else {
		message += fmt.Sprintf(" Added %d channel members to ~%s.", channelAdded, channel.Name)
		if plan.AlsoInviteToTeam {
			message += fmt.Sprintf(" Added %d team members.", teamAdded)
		}
	}
	if p.getConfiguration().GoogleGroupsSyncMode == "continuous" {
		message += " Future syncs run continuously with the configured delay between operations."
	} else {
		message += " Next runs are scheduled at the 23rd minute of each hour."
	}
	message += " Members are never removed automatically."
	if len(failures) > 0 {
		message += " Some members could not be added: " + strings.Join(failures, "; ") + ". The next scheduled run will retry."
	}
	return message, nil
}
