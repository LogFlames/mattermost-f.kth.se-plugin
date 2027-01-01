package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/kvutil"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mattermostutil"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/groupapi"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

func syncTargetLabel(job googleGroupSync) string {
	if job.ChannelID == "" {
		return "team"
	}
	return "channel"
}

func (p *Plugin) requireGoogleSyncChannelMember(channelID, userID string) error {
	member, appErr := p.API.GetChannelMember(channelID, userID)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return fmt.Errorf("you are no longer a member of the target channel")
		}
		return fmt.Errorf("check your channel membership: %s", appErr.Error())
	}
	if member == nil {
		return fmt.Errorf("you are no longer a member of the target channel")
	}
	return nil
}

// googleGroupAddStatus classifies a Google Group member for a one-off or
// synced addition to a team (empty channel ID) or channel.
type googleGroupAddStatus int

const (
	// googleGroupAddIgnored: not a user, the fallback account, deactivated, or
	// a bot when the target is a team.
	googleGroupAddIgnored googleGroupAddStatus = iota
	googleGroupAddNoAccount
	googleGroupAddNotTeamMember
	googleGroupAddAlreadyMember
	googleGroupAddMissing
)

// googleGroupAddCandidate applies the account-resolution rules shared by
// syncs, the one-off add commands, and the admin dashboard.
func (p *Plugin) googleGroupAddCandidate(member groupapi.Member, teamID, channelID string) (*model.User, googleGroupAddStatus, error) {
	if member.Email == "" || !strings.EqualFold(member.Type, "USER") || p.isGoogleFallbackEmail(member.Email) {
		return nil, googleGroupAddIgnored, nil
	}
	user, appErr := p.googleGroupMattermostUser(member.Email)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return nil, googleGroupAddNoAccount, nil
		}
		return nil, googleGroupAddIgnored, fmt.Errorf("find Mattermost user %q: %s", member.Email, appErr.Error())
	}
	if user == nil {
		return nil, googleGroupAddNoAccount, nil
	}
	if user.DeleteAt != 0 || (channelID == "" && user.IsBot) {
		return user, googleGroupAddIgnored, nil
	}
	teamMember, appErr := p.API.GetTeamMember(teamID, user.Id)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		return user, googleGroupAddIgnored, fmt.Errorf("check team membership for %q: %s", member.Email, appErr.Error())
	}
	inTeam := appErr == nil && teamMember != nil && teamMember.DeleteAt == 0
	if channelID == "" {
		if inTeam {
			return user, googleGroupAddAlreadyMember, nil
		}
		return user, googleGroupAddMissing, nil
	}
	if !inTeam {
		return user, googleGroupAddNotTeamMember, nil
	}
	channelMember, appErr := p.API.GetChannelMember(channelID, user.Id)
	if appErr == nil && channelMember != nil {
		return user, googleGroupAddAlreadyMember, nil
	}
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		return user, googleGroupAddIgnored, fmt.Errorf("check channel membership for %q: %s", member.Email, appErr.Error())
	}
	return user, googleGroupAddMissing, nil
}

// addGoogleGroupChannelMember adds a user and reports whether this call added
// them; a concurrent addition is not an error.
func (p *Plugin) addGoogleGroupChannelMember(channelID, userID, label string) (bool, error) {
	if _, appErr := p.API.AddChannelMember(channelID, userID); appErr != nil {
		memberNow, checkErr := p.API.GetChannelMember(channelID, userID)
		if checkErr == nil && memberNow != nil {
			return false, nil
		}
		return false, fmt.Errorf("add %q to channel: %s", label, appErr.Error())
	}
	return true, nil
}

// addGoogleGroupTeamMember adds a user and reports whether this call added
// them; a concurrent addition is not an error.
func (p *Plugin) addGoogleGroupTeamMember(teamID, userID, label string) (bool, error) {
	if _, appErr := p.API.CreateTeamMember(teamID, userID); appErr != nil {
		memberNow, checkErr := p.API.GetTeamMember(teamID, userID)
		if checkErr == nil && memberNow != nil && memberNow.DeleteAt == 0 {
			return false, nil
		}
		return false, fmt.Errorf("add %q to team: %s", label, appErr.Error())
	}
	return true, nil
}

func (p *Plugin) syncGoogleGroupMembers(snapshot *groupapi.Snapshot, job googleGroupSync, notify bool) (int, error) {
	added := 0
	var firstErr error
	for _, member := range snapshot.Members {
		if config := p.getConfiguration(); !config.ChannelSyncEnabled {
			return added, mattermostutil.FirstError(firstErr, fmt.Errorf("Google team and channel operations are disabled"))
		}
		if job.DeadlineAt != 0 && time.Now().UnixMilli() >= job.DeadlineAt {
			return added, mattermostutil.FirstError(firstErr, fmt.Errorf("Google Group sync expired"))
		}
		user, status, err := p.googleGroupAddCandidate(member, job.TeamID, job.ChannelID)
		if err != nil {
			firstErr = mattermostutil.FirstError(firstErr, err)
			continue
		}
		if status != googleGroupAddMissing {
			continue
		}
		if job.DeadlineAt != 0 && time.Now().UnixMilli() >= job.DeadlineAt {
			return added, mattermostutil.FirstError(firstErr, fmt.Errorf("Google Group sync expired"))
		}
		if config := p.getConfiguration(); !config.ChannelSyncEnabled {
			return added, mattermostutil.FirstError(firstErr, fmt.Errorf("Google team and channel operations are disabled"))
		}
		ok, err := p.addGoogleGroupChannelMember(job.ChannelID, user.Id, member.Email)
		if err != nil {
			firstErr = mattermostutil.FirstError(firstErr, err)
		}
		if !ok {
			continue
		}
		added++
		if notify {
			if err := p.notifyGoogleGroupSyncAddition(job, user.Id); err != nil {
				p.reportError("Could not send Google Group sync addition notification", "user_id", user.Id, "channel_id", job.ChannelID, "error", err)
			}
		}
	}
	return added, firstErr
}

func (p *Plugin) syncGoogleGroupTeamMembers(snapshot *groupapi.Snapshot, teamID string) (int, error) {
	return p.syncGoogleGroupTeamMembersUntil(snapshot, googleGroupSync{TeamID: teamID}, false)
}

func (p *Plugin) syncGoogleGroupTeamMembersUntil(snapshot *groupapi.Snapshot, job googleGroupSync, notify bool) (int, error) {
	added := 0
	var firstErr error
	for _, member := range snapshot.Members {
		if config := p.getConfiguration(); !config.ChannelSyncEnabled {
			return added, mattermostutil.FirstError(firstErr, fmt.Errorf("Google team and channel operations are disabled"))
		}
		if job.DeadlineAt != 0 && time.Now().UnixMilli() >= job.DeadlineAt {
			return added, mattermostutil.FirstError(firstErr, fmt.Errorf("Google Group sync expired"))
		}
		user, status, err := p.googleGroupAddCandidate(member, job.TeamID, "")
		if err != nil {
			firstErr = mattermostutil.FirstError(firstErr, err)
			continue
		}
		if status != googleGroupAddMissing {
			continue
		}
		if job.DeadlineAt != 0 && time.Now().UnixMilli() >= job.DeadlineAt {
			return added, mattermostutil.FirstError(firstErr, fmt.Errorf("Google Group sync expired"))
		}
		if config := p.getConfiguration(); !config.ChannelSyncEnabled {
			return added, mattermostutil.FirstError(firstErr, fmt.Errorf("Google team and channel operations are disabled"))
		}
		ok, err := p.addGoogleGroupTeamMember(job.TeamID, user.Id, member.Email)
		if err != nil {
			firstErr = mattermostutil.FirstError(firstErr, err)
		}
		if !ok {
			continue
		}
		added++
		if notify {
			if err := p.notifyGoogleGroupSyncAddition(job, user.Id); err != nil {
				p.reportError("Could not send Google Group team sync addition notification", "user_id", user.Id, "team_id", job.TeamID, "error", err)
			}
		}
	}
	return added, firstErr
}

func (p *Plugin) removeGoogleGroupTeamMembers(snapshot *groupapi.Snapshot, teamID, requesterID string) (int, error) {
	removed := 0
	var firstErr error
	for _, member := range snapshot.Members {
		if config := p.getConfiguration(); !config.ChannelSyncEnabled {
			return removed, mattermostutil.FirstError(firstErr, fmt.Errorf("Google team and channel operations are disabled"))
		}
		if member.Email == "" || !strings.EqualFold(member.Type, "USER") {
			continue
		}
		user, appErr := p.googleGroupMattermostUser(member.Email)
		if appErr != nil {
			if appErr.StatusCode != http.StatusNotFound {
				firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("find Mattermost user %q: %s", member.Email, appErr.Error()))
			}
			continue
		}
		if user == nil || user.Id == requesterID {
			continue
		}
		teamMember, appErr := p.API.GetTeamMember(teamID, user.Id)
		if appErr != nil {
			if appErr.StatusCode != http.StatusNotFound {
				firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("check team membership for %q: %s", member.Email, appErr.Error()))
			}
			continue
		}
		if teamMember == nil || teamMember.DeleteAt != 0 {
			continue
		}
		if appErr := p.API.DeleteTeamMember(teamID, user.Id, requesterID); appErr != nil {
			firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("remove %q from team: %s", member.Email, appErr.Error()))
			continue
		}
		removed++
	}
	return removed, firstErr
}

func (p *Plugin) removeGoogleGroupChannelMembers(snapshot *groupapi.Snapshot, channelID, requesterID string) (int, error) {
	removed := 0
	var firstErr error
	for _, member := range snapshot.Members {
		if config := p.getConfiguration(); !config.ChannelSyncEnabled {
			return removed, mattermostutil.FirstError(firstErr, fmt.Errorf("Google team and channel operations are disabled"))
		}
		if member.Email == "" || !strings.EqualFold(member.Type, "USER") {
			continue
		}
		user, appErr := p.googleGroupMattermostUser(member.Email)
		if appErr != nil {
			if appErr.StatusCode != http.StatusNotFound {
				firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("find Mattermost user %q: %s", member.Email, appErr.Error()))
			}
			continue
		}
		if user == nil || user.Id == requesterID {
			continue
		}
		channelMember, appErr := p.API.GetChannelMember(channelID, user.Id)
		if appErr != nil {
			if appErr.StatusCode != http.StatusNotFound {
				firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("check channel membership for %q: %s", member.Email, appErr.Error()))
			}
			continue
		}
		if channelMember == nil {
			continue
		}
		if appErr := p.API.DeleteChannelMember(channelID, user.Id); appErr != nil {
			firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("remove %q from channel: %s", member.Email, appErr.Error()))
			continue
		}
		removed++
	}
	return removed, firstErr
}

func (p *Plugin) googleGroupSyncRecords() ([]googleGroupSyncRecord, error) {
	var jobs []googleGroupSyncRecord
	keys, err := kvutil.ListKeys(p.API, googleGroupSyncPrefix, 100)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		data, appErr := p.API.KVGet(key)
		if appErr != nil {
			return nil, appErr
		}
		if len(data) == 0 {
			continue
		}
		var job googleGroupSync
		if err := json.Unmarshal(data, &job); err != nil {
			return nil, fmt.Errorf("decode Google Group sync %q: %w", key, err)
		}
		jobs = append(jobs, googleGroupSyncRecord{Key: key, Data: data, Job: job})
	}
	return jobs, nil
}

func (p *Plugin) runGoogleGroupSyncJobs(ctx context.Context) {
	var contention googleSyncLockContention
	p.runGoogleGroupSyncJobsMode(ctx, false, &contention)
}

func (p *Plugin) runGoogleGroupSyncJobsMode(ctx context.Context, continuous bool, contention *googleSyncLockContention) (wait time.Duration) {
	const retryDelay = 2 * time.Second
	config := p.getConfiguration()
	if !config.ChannelSyncEnabled {
		*contention = googleSyncLockContention{}
		return 30 * time.Second
	}
	if (config.GoogleGroupsSyncMode == "continuous") != continuous {
		*contention = googleSyncLockContention{}
		return 0
	}
	// Avoid contending with other operations for the lock when no syncs exist.
	if keys, err := kvutil.ListKeys(p.API, googleGroupSyncPrefix, 100); err == nil && len(keys) == 0 {
		*contention = googleSyncLockContention{}
		if continuous {
			return 30 * time.Second
		}
		return 0
	}
	lock, err := cluster.NewMutex(p.API, "google_groups_sync")
	if err != nil {
		p.reportError("Create Google Group sync lock failed", "error", err)
		return retryDelay
	}
	lockCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	attemptStarted := time.Now()
	if err := lock.LockWithContext(lockCtx); err != nil {
		if ctx.Err() == nil {
			contention.busy = true
			config := p.getConfiguration()
			if config.ChannelSyncEnabled && (config.GoogleGroupsSyncMode == "continuous") == continuous &&
				contention.shouldReport(attemptStarted, time.Now()) {
				p.reportError("Lock Google Group sync failed", "error", err)
			}
		}
		return retryDelay
	}
	defer lock.Unlock()
	*contention = googleSyncLockContention{}

	config = p.getConfiguration()
	if !continuous {
		if p.getConfiguration().GoogleGroupsSyncMode == "continuous" {
			return 0
		}
	} else if config.GoogleGroupsSyncMode != "continuous" {
		return 0
	}

	var state googleContinuousSyncState
	if continuous {
		data, appErr := p.API.KVGet(googleGroupContinuousStateKey)
		if appErr != nil {
			p.reportError("Read continuous Google Group sync state failed", "error", appErr)
			return retryDelay
		}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &state); err != nil {
				p.reportError("Decode continuous Google Group sync state failed", "error", err)
				return retryDelay
			}
		}
		delay := time.Duration(config.GoogleGroupsSyncDelaySeconds) * time.Second
		if delay <= 0 {
			p.reportError("Invalid continuous Google Group sync delay")
			return retryDelay
		}
		if state.CompletedAt != 0 {
			if remaining := time.Until(time.Unix(0, state.CompletedAt).Add(delay)); remaining > 0 {
				return remaining
			}
		}
	}

	keys, appErr := kvutil.ListKeys(p.API, googleGroupSyncPrefix, 100)
	if appErr != nil {
		p.reportError("List Google Group syncs failed", "error", appErr)
		return retryDelay
	}
	var records []googleGroupSyncRecord
	for _, key := range keys {
		if ctx.Err() != nil {
			return retryDelay
		}
		data, appErr := p.API.KVGet(key)
		if appErr != nil {
			p.reportError("Read Google Group sync failed", "key", key, "error", appErr)
			continue
		}
		if len(data) == 0 {
			continue
		}
		var job googleGroupSync
		if err := json.Unmarshal(data, &job); err != nil {
			p.reportError("Decode Google Group sync failed", "key", key, "error", err)
			continue
		}
		records = append(records, googleGroupSyncRecord{Key: key, Data: data, Job: job})
	}
	if continuous {
		if p.getConfiguration().GoogleGroupsSyncMode != "continuous" {
			return 0
		}
		sort.Slice(records, func(i, j int) bool {
			return googleContinuousSyncOrder(records[i]) < googleContinuousSyncOrder(records[j])
		})
	} else {
		sort.SliceStable(records, func(i, j int) bool {
			return records[i].Job.ChannelID == "" && records[j].Job.ChannelID != ""
		})
	}
	if continuous {
		if len(records) == 0 {
			return 30 * time.Second
		}
		index := sort.Search(len(records), func(i int) bool {
			return googleContinuousSyncOrder(records[i]) > state.Cursor
		})
		if index == len(records) {
			index = 0
		}
		records = records[index : index+1]
		state.Cursor = googleContinuousSyncOrder(records[0])
		defer func() {
			state.CompletedAt = time.Now().UnixNano()
			data, marshalErr := json.Marshal(state)
			if marshalErr != nil {
				p.reportError("Encode continuous Google Group sync state failed", "error", marshalErr)
				wait = retryDelay
				return
			}
			if appErr := p.API.KVSet(googleGroupContinuousStateKey, data); appErr != nil {
				p.reportError("Save continuous Google Group sync state failed", "error", appErr)
				wait = retryDelay
			}
		}()
	}
	for _, record := range records {
		if ctx.Err() != nil {
			return retryDelay
		}
		if config := p.getConfiguration(); !config.ChannelSyncEnabled {
			return 30 * time.Second
		}
		if !continuous && p.getConfiguration().GoogleGroupsSyncMode == "continuous" {
			return 0
		}
		key, data, job := record.Key, record.Data, record.Job
		now := time.Now()
		if now.UnixMilli() >= job.DeadlineAt {
			if appErr := p.API.KVDelete(key); appErr != nil {
				p.reportError("Expire Google Group sync failed", "group", job.GroupEmail, "error", appErr)
			} else {
				p.API.LogInfo("Google Group sync expired", "group", job.GroupEmail, "channel_id", job.ChannelID)
				p.auditAt(auditSyncs, fmt.Sprintf("Google Group sync expired: group `%s`, team `%s`, channel `%s`.", job.GroupEmail, job.TeamID, job.ChannelID))
			}
			continue
		}
		nextSyncAt := googleGroupNextSyncAt(job, now)
		if !continuous && job.LastSyncedAt > 0 && (nextSyncAt == 0 || now.UnixMilli() < nextSyncAt) {
			continue
		}
		if !p.googleGroupTeamAdmin(job.CreatedBy, job.TeamID) {
			p.reportError("Scheduled Google Group sync creator is no longer an admin", "group", job.GroupEmail, "channel_id", job.ChannelID)
			continue
		}
		if err := p.verifyGoogleGroupSyncRequester(job); err != nil {
			p.reportError("Scheduled Google Group sync creator cannot read group", "group", job.GroupEmail, "channel_id", job.ChannelID, "error", err)
			continue
		}
		delegatedEmail, err := p.googleGroupActingEmail(job.CreatedBy)
		if err != nil {
			p.reportError("Scheduled Google Group sync creator account is unavailable", "group", job.GroupEmail, "error", err)
			continue
		}
		adminEmail, adminOK := p.googleOrganizationEmail(p.getConfiguration().GoogleGroupsSyncAdminEmail)
		if adminOK && strings.EqualFold(delegatedEmail, adminEmail) && !strings.EqualFold(job.DelegatedEmail, delegatedEmail) {
			job.DelegatedEmail = delegatedEmail
			job.ActingEmail = delegatedEmail
			job.AdminFallback = false
		}
		if job.AdminFallback {
			adminEmail, ok := p.googleOrganizationEmail(p.getConfiguration().GoogleGroupsSyncAdminEmail)
			if !ok || !strings.EqualFold(adminEmail, job.ActingEmail) {
				p.reportError("Scheduled Google Group sync admin account is unavailable or changed", "group", job.GroupEmail, "channel_id", job.ChannelID)
				continue
			}
		}
		var channel *model.Channel
		if job.ChannelID == "" {
			if message := p.googleGroupTeamPermissionMessage(job.CreatedBy, job.TeamID, model.PermissionAddUserToTeam, "add"); message != "" {
				p.reportError("Scheduled Google Group team sync creator lacks permission", "group", job.GroupEmail, "team_id", job.TeamID, "error", message)
				continue
			}
			team, appErr := p.API.GetTeam(job.TeamID)
			if appErr != nil && appErr.StatusCode != http.StatusNotFound {
				p.reportError("Load team for Google Group sync failed", "group", job.GroupEmail, "team_id", job.TeamID, "error", appErr)
				continue
			}
			if team == nil || team.DeleteAt != 0 {
				if deleteErr := p.API.KVDelete(key); deleteErr != nil {
					p.reportError("Delete Google Group sync for inactive team failed", "group", job.GroupEmail, "team_id", job.TeamID, "error", deleteErr)
				} else {
					p.auditAt(auditSyncs, fmt.Sprintf("Google Group sync stopped for inactive team: group `%s`, team `%s`.", job.GroupEmail, job.TeamID))
				}
				continue
			}
		} else {
			var appErr *model.AppError
			channel, appErr = p.API.GetChannel(job.ChannelID)
			if appErr != nil {
				p.reportError("Load channel for Google Group sync failed", "group", job.GroupEmail, "channel_id", job.ChannelID, "error", appErr)
				continue
			}
			if channel == nil || channel.DeleteAt != 0 || channel.TeamId != job.TeamID ||
				(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
				if deleteErr := p.API.KVDelete(key); deleteErr != nil {
					p.reportError("Delete Google Group sync for inactive channel failed", "group", job.GroupEmail, "error", deleteErr)
				} else {
					p.auditAt(auditSyncs, fmt.Sprintf("Google Group sync stopped for inactive channel: group `%s`, team `%s`, channel `%s`.", job.GroupEmail, job.TeamID, job.ChannelID))
				}
				continue
			}
			if message := p.googleGroupChannelMemberPermissionMessage(job.CreatedBy, channel); message != "" {
				p.reportError("Scheduled Google Group sync creator lacks channel member permission", "group", job.GroupEmail, "channel_id", job.ChannelID, "error", message)
				continue
			}
		}
		snapshot, err := p.googleGroupSnapshot(job.GroupEmail, job.ActingEmail, true)
		if err != nil {
			p.reportError("Read Google Group for scheduled sync failed", "group", job.GroupEmail, "channel_id", job.ChannelID, "error", err)
			continue
		}
		if message := p.googleGroupChannelPermissionMessage(job.CreatedBy, job.TeamID, len(snapshot.Members)); message != "" {
			p.reportError("Scheduled Google Group sync creator lacks permission for group size", "group", job.GroupEmail, "channel_id", job.ChannelID, "error", message)
			continue
		}
		if job.ChannelID == "" {
			added, syncErr := p.syncGoogleGroupTeamMembersUntil(snapshot, job, true)
			if syncErr != nil {
				p.reportError("Scheduled Google Group team sync completed with errors", "group", job.GroupEmail, "team_id", job.TeamID, "added", added, "error", syncErr)
				if added > 0 {
					p.auditAt(auditAll, fmt.Sprintf("Scheduled Google Group sync partially added %d members: group `%s`, team `%s`.", added, job.GroupEmail, job.TeamID))
				}
				continue
			}
			if added > 0 {
				p.auditAt(auditAll, fmt.Sprintf("Scheduled Google Group sync added %d members: group `%s`, team `%s`.", added, job.GroupEmail, job.TeamID))
			}
		} else {
			added, syncErr := p.syncGoogleGroupMembers(snapshot, job, true)
			if syncErr != nil {
				p.reportError("Scheduled Google Group sync completed with errors", "group", job.GroupEmail, "channel_id", job.ChannelID, "added", added, "error", syncErr)
				if added > 0 {
					p.auditAt(auditAll, fmt.Sprintf("Scheduled Google Group sync partially added %d members: group `%s`, channel `%s`.", added, job.GroupEmail, job.ChannelID))
				}
				continue
			}
			if added > 0 {
				p.auditAt(auditAll, fmt.Sprintf("Scheduled Google Group sync added %d members: group `%s`, channel `%s`.", added, job.GroupEmail, job.ChannelID))
			}
		}
		job.GroupName = googleGroupName(snapshot.Group)
		job.LastSyncedAt = time.Now().UnixMilli()
		updated, err := json.Marshal(job)
		if err != nil {
			p.reportError("Encode Google Group sync status failed", "group", job.GroupEmail, "error", err)
			continue
		}
		saved, appErr := p.API.KVSetWithOptions(key, updated, model.PluginKVSetOptions{Atomic: true, OldValue: data})
		if appErr != nil || !saved {
			message := "sync record changed before its status could be saved"
			if appErr != nil {
				message = appErr.Error()
			}
			p.reportError("Save Google Group sync status failed", "group", job.GroupEmail, "error", message)
		}
	}
	return 0
}
