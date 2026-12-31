package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/scheduledmembership"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

type googleGroupSyncConsoleEntry struct {
	googleGroupSync
	TeamName       string `json:"team_name"`
	ChannelName    string `json:"channel_name"`
	ChannelDisplay string `json:"channel_display_name"`
	ChannelDeleted bool   `json:"channel_deleted"`
	CreatorName    string `json:"creator_name"`
	NextSyncAt     int64  `json:"next_sync_at"`
	SyncMode       string `json:"sync_mode,omitempty"`
	RecordHash     string `json:"record_hash"`
}

type scheduledRemovalConsoleEntry struct {
	ID          string `json:"id"`
	TeamName    string `json:"team_name"`
	Selection   string `json:"selection"`
	Exemptions  string `json:"exemptions"`
	ScheduledAt int64  `json:"scheduled_at"`
	State       string `json:"state"`
	DM          bool   `json:"dm"`
	Contact     string `json:"contact,omitempty"`
	CreatorName string `json:"creator_name"`
}

type googleGroupSyncOverview struct {
	Syncs []googleGroupSyncConsoleEntry `json:"syncs"`
	Cycle string                        `json:"cycle"`
}

func writeGoogleGroupsConsoleError(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
}

func (p *Plugin) authorizeGoogleGroupsConsoleRequest(w http.ResponseWriter, r *http.Request, method, operation string) string {
	userID := r.Header.Get("Mattermost-User-Id")
	if userID == "" {
		writeGoogleGroupsConsoleError(w, http.StatusUnauthorized, "Sign in to "+operation+".")
		return ""
	}
	if !p.isSystemAdmin(userID) {
		writeGoogleGroupsConsoleError(w, http.StatusForbidden, "Only system admins can "+operation+".")
		return ""
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		writeGoogleGroupsConsoleError(w, http.StatusMethodNotAllowed, "Method not allowed.")
		return ""
	}
	return userID
}

func (p *Plugin) serveGoogleGroupSyncOverview(w http.ResponseWriter, r *http.Request) {
	if p.authorizeGoogleGroupsConsoleRequest(w, r, http.MethodGet, "view Google Group syncs across teams") == "" {
		return
	}
	overview, err := p.googleGroupSyncsForConsole()
	if err != nil {
		p.reportError("Load Google Group sync overview failed", "error", err)
		writeGoogleGroupsConsoleError(w, http.StatusInternalServerError, "Could not load Google Group syncs. Check server logs and try again.")
		return
	}
	_ = json.NewEncoder(w).Encode(overview)
}

func (p *Plugin) serveScheduledTeamRemovalStatus(w http.ResponseWriter, r *http.Request) {
	if p.authorizeGoogleGroupsConsoleRequest(w, r, http.MethodGet, "view scheduled team removals") == "" {
		return
	}
	removals, err := p.scheduledRemovalsForConsole()
	if err != nil {
		p.reportError("Load scheduled team removal status failed", "error", err)
		writeGoogleGroupsConsoleError(w, http.StatusInternalServerError, "Could not load scheduled team removals. Check server logs and try again.")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string][]scheduledRemovalConsoleEntry{"removals": removals})
}

func (p *Plugin) serveGoogleGroupsConsoleAction(w http.ResponseWriter, r *http.Request) {
	isRemoval := r.URL.Path == "/google-groups/removals/cancel"
	operation := "manage Google Group syncs"
	if isRemoval {
		operation = "cancel scheduled team removals"
	}
	userID := p.authorizeGoogleGroupsConsoleRequest(w, r, http.MethodPost, operation)
	if userID == "" {
		return
	}
	fail := func(status int, message string) {
		writeGoogleGroupsConsoleError(w, status, message)
	}
	var target struct {
		TeamID     string `json:"team_id"`
		ChannelID  string `json:"channel_id"`
		GroupEmail string `json:"group_email"`
		RecordHash string `json:"record_hash"`
		ID         string `json:"id"`
	}
	if isRemoval {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&target); err != nil || !model.IsValidId(target.ID) {
			fail(http.StatusBadRequest, "Specify the scheduled removal to cancel.")
			return
		}
	}
	if r.URL.Path == "/google-groups/syncs/stop" {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&target); err != nil ||
			target.TeamID == "" || target.GroupEmail == "" || target.RecordHash == "" {
			fail(http.StatusBadRequest, "Specify the sync to stop and refresh the overview if necessary.")
			return
		}
	}
	lock, err := cluster.NewMutex(p.API, "google_groups_sync")
	if err != nil {
		p.reportError("Create Google Group sync lock failed", "error", err)
		fail(http.StatusInternalServerError, "Could not lock Google Group syncs.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := lock.LockWithContext(ctx); err != nil {
		fail(http.StatusServiceUnavailable, "Google Group syncs are busy. Please try again.")
		return
	}
	defer lock.Unlock()

	config := p.getConfiguration()
	if (r.URL.Path == "/google-groups/usergroup-syncs/run" && !config.UsergroupSyncEnabled) ||
		(r.URL.Path != "/google-groups/usergroup-syncs/run" && !config.ChannelSyncEnabled) {
		fail(http.StatusServiceUnavailable, "This Google Groups feature is disabled.")
		return
	}
	if isRemoval {
		job, err := p.loadScheduledMembershipJob(target.ID)
		if errors.Is(err, errScheduledMembershipJobNotFound) {
			fail(http.StatusConflict, "The scheduled removal has already finished or was cancelled. Refresh the removal status.")
			return
		}
		if err == nil {
			err = p.deleteScheduledMembershipJob(job.ID)
		}
		if err != nil {
			p.reportError("Cancel scheduled team removal failed", "job_id", target.ID, "error", err)
			fail(http.StatusInternalServerError, "Could not cancel the scheduled removal. Please retry.")
			return
		}
		p.auditAt(auditSyncs, fmt.Sprintf("User `%s` cancelled scheduled team removal `%s` (team `%s`).", userID, job.ID, job.TargetID))
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "Scheduled removal cancelled. Users already removed stay removed."})
		return
	}
	if r.URL.Path == "/google-groups/usergroup-syncs/run" {
		err := p.runGoogleUsergroupSyncs(r.Context())
		p.auditAt(auditUsers, fmt.Sprintf("User `%s` ran Google usergroup syncs: incomplete=%t.", userID, err != nil))
		if err != nil {
			p.reportError("Manual Google usergroup sync failed", "error", err)
			fail(http.StatusInternalServerError, "One or more usergroup syncs failed. Check server logs.")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "Usergroup syncs completed using the saved configuration."})
		return
	}
	key := googleGroupSyncKey(target.TeamID, target.ChannelID, target.GroupEmail)
	data, appErr := p.API.KVGet(key)
	if appErr != nil {
		p.reportError("Read Google Group sync for removal failed", "error", appErr)
		fail(http.StatusInternalServerError, "Could not load the sync. Please retry.")
		return
	}
	var job googleGroupSync
	if len(data) == 0 || googleGroupRecordHash(data) != target.RecordHash {
		fail(http.StatusConflict, "The sync changed or was removed. Refresh the overview and try again.")
		return
	}
	if err := json.Unmarshal(data, &job); err != nil || job.TeamID != target.TeamID || job.ChannelID != target.ChannelID || !strings.EqualFold(job.GroupEmail, target.GroupEmail) {
		fail(http.StatusConflict, "The sync record does not match the selected target. Refresh the overview.")
		return
	}
	if appErr := p.API.KVDelete(key); appErr != nil {
		p.reportError("Remove Google Group sync failed", "error", appErr)
		fail(http.StatusInternalServerError, "Could not stop the sync. Please retry.")
		return
	}
	p.auditAt(auditSyncs, fmt.Sprintf("User `%s` stopped Google Group sync for group `%s`, team `%s`, channel `%s`.", userID, job.GroupEmail, job.TeamID, job.ChannelID))
	_ = json.NewEncoder(w).Encode(map[string]string{"message": "Sync stopped. Existing members were not removed."})
}

func (p *Plugin) googleGroupSyncsForConsole() (*googleGroupSyncOverview, error) {
	records, err := p.googleGroupSyncRecords()
	if err != nil {
		return nil, err
	}
	teams := make(map[string]*model.Team)
	channels := make(map[string]*model.Channel)
	users := make(map[string]*model.User)
	entries := make([]googleGroupSyncConsoleEntry, 0, len(records))
	now := time.Now()
	config := p.getConfiguration()
	cycle, _, err := googleGroupSyncCycleDescription(records, config, now)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		job := record.Job
		if _, ok := teams[job.TeamID]; !ok && job.TeamID != "" {
			team, appErr := p.API.GetTeam(job.TeamID)
			if appErr != nil && appErr.StatusCode != http.StatusNotFound {
				return nil, fmt.Errorf("load team %q: %s", job.TeamID, appErr.Error())
			}
			if appErr == nil && team == nil {
				return nil, fmt.Errorf("load team %q: empty response", job.TeamID)
			}
			teams[job.TeamID] = team
		}
		if _, ok := channels[job.ChannelID]; !ok && job.ChannelID != "" {
			channel, appErr := p.API.GetChannel(job.ChannelID)
			if appErr != nil && appErr.StatusCode != http.StatusNotFound {
				return nil, fmt.Errorf("load channel %q: %s", job.ChannelID, appErr.Error())
			}
			if appErr == nil && channel == nil {
				return nil, fmt.Errorf("load channel %q: empty response", job.ChannelID)
			}
			channels[job.ChannelID] = channel
		}
		if _, ok := users[job.CreatedBy]; !ok && job.CreatedBy != "" {
			user, appErr := p.API.GetUser(job.CreatedBy)
			if appErr != nil && appErr.StatusCode != http.StatusNotFound {
				return nil, fmt.Errorf("load sync creator %q: %s", job.CreatedBy, appErr.Error())
			}
			if appErr == nil && user == nil {
				return nil, fmt.Errorf("load sync creator %q: empty response", job.CreatedBy)
			}
			users[job.CreatedBy] = user
		}
		entry := googleGroupSyncConsoleEntry{
			googleGroupSync: job,
			RecordHash:      googleGroupRecordHash(record.Data),
		}
		if config.GoogleGroupsSyncMode == "continuous" {
			entry.SyncMode = "continuous"
		} else {
			entry.NextSyncAt = googleGroupNextSyncAt(job, now)
		}
		if team := teams[job.TeamID]; team != nil {
			entry.TeamName = team.DisplayName
		}
		if channel := channels[job.ChannelID]; channel != nil {
			entry.ChannelName = channel.Name
			entry.ChannelDisplay = channel.DisplayName
			entry.ChannelDeleted = channel.DeleteAt != 0
		}
		if user := users[job.CreatedBy]; user != nil {
			entry.CreatorName = user.Username
		}
		entries = append(entries, entry)
	}
	return &googleGroupSyncOverview{Syncs: entries, Cycle: cycle}, nil
}

func (p *Plugin) scheduledRemovalsForConsole() ([]scheduledRemovalConsoleEntry, error) {
	jobs, err := p.scheduledMembershipJobs()
	if err != nil {
		return nil, err
	}
	location, err := time.LoadLocation(scheduledmembership.TimeZone)
	if err != nil {
		return nil, err
	}
	entries := make([]scheduledRemovalConsoleEntry, 0, len(jobs))
	for _, job := range jobs {
		if job.TargetType != scheduledmembership.TargetTeam || job.Action != scheduledmembership.ActionRemove {
			continue
		}
		entry := scheduledRemovalConsoleEntry{
			ID: job.ID, TeamName: job.TargetID, Selection: teamRemovalSelectorLabel(job),
			Exemptions: teamRemovalExemptionLabels(job.Exemptions), State: job.State, DM: job.DM, Contact: job.ContactLabel,
			CreatorName: job.CreatedBy,
		}
		if at, err := p.teamRemovalTime(job, location); err == nil {
			entry.ScheduledAt = at.UnixMilli()
		}
		if team, appErr := p.API.GetTeam(job.TargetID); appErr == nil && team != nil {
			entry.TeamName = team.DisplayName
		}
		if user, appErr := p.API.GetUser(job.CreatedBy); appErr == nil && user != nil {
			entry.CreatorName = user.Username
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
