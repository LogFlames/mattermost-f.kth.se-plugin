package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/scheduledmembership"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

const (
	teamRemovalIdleDelay   = time.Hour
	teamRemovalRetryDelay  = 5 * time.Minute
	teamRemovalBatchBudget = 15 * time.Second
)

func (p *Plugin) wakeTeamRemovalWorker() {
	p.configurationLock.RLock()
	defer p.configurationLock.RUnlock()
	if p.teamRemovalWake != nil {
		select {
		case p.teamRemovalWake <- struct{}{}:
		default:
		}
	}
}

func (p *Plugin) runTeamRemovalWorker(ctx context.Context, wake <-chan struct{}, location *time.Location) {
	reported := make(map[string]string)
	for {
		delay := p.runTeamRemovals(ctx, location, reported)
		if _, ok := worker.Wait(ctx, wake, delay); !ok {
			return
		}
	}
}

// runTeamRemovals advances due jobs and returns the delay until the next check.
// reported deduplicates repeated errors per job across runs.
func (p *Plugin) runTeamRemovals(ctx context.Context, location *time.Location, reported map[string]string) time.Duration {
	if !p.getConfiguration().ChannelSyncEnabled {
		return teamRemovalIdleDelay
	}
	jobs, err := p.scheduledMembershipJobs()
	if err != nil {
		p.reportError("List scheduled team removals failed", "error", err)
		return teamRemovalRetryDelay
	}
	delay := teamRemovalIdleDelay
	active := make(map[string]bool, len(jobs))
	for _, job := range jobs {
		if job.TargetType != scheduledmembership.TargetTeam || job.Action != scheduledmembership.ActionRemove {
			continue
		}
		active[job.ID] = true
		next, err := p.advanceTeamRemoval(ctx, job.ID, location)
		if ctx.Err() != nil {
			return 0
		}
		if err != nil {
			if reported[job.ID] != err.Error() {
				reported[job.ID] = err.Error()
				p.reportError("Scheduled team removal paused; it will be retried", "job_id", job.ID, "team_id", job.TargetID, "error", err)
			}
			delay = min(delay, teamRemovalRetryDelay)
			continue
		}
		delete(reported, job.ID)
		if !next.IsZero() {
			delay = min(delay, time.Until(next))
		}
	}
	for id := range reported {
		if !active[id] {
			delete(reported, id)
		}
	}
	return max(delay, time.Second)
}

// advanceTeamRemoval processes a job in lock-bounded batches until it waits,
// finishes, or fails. A zero time means the job needs no further wake-up.
func (p *Plugin) advanceTeamRemoval(ctx context.Context, id string, location *time.Location) (time.Time, error) {
	for {
		next, more, err := p.advanceTeamRemovalBatch(ctx, id, location)
		if err != nil || !more || ctx.Err() != nil {
			return next, err
		}
	}
}

func (p *Plugin) advanceTeamRemovalBatch(ctx context.Context, id string, location *time.Location) (time.Time, bool, error) {
	lock, err := cluster.NewMutex(p.API, "google_groups_sync")
	if err != nil {
		return time.Time{}, false, fmt.Errorf("create lock: %w", err)
	}
	lockCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := lock.LockWithContext(lockCtx); err != nil {
		return time.Time{}, false, fmt.Errorf("Google Group operations are busy: %w", err)
	}
	defer lock.Unlock()

	if !p.getConfiguration().ChannelSyncEnabled {
		return time.Time{}, false, nil
	}
	job, err := p.loadScheduledMembershipJob(id)
	if errors.Is(err, errScheduledMembershipJobNotFound) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	applyAt, err := p.teamRemovalTime(job, location)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("invalid scheduled removal settings: %w", err)
	}
	step, at := scheduledmembership.Next(job.State, job.DM, applyAt, time.Now(), location)
	switch step {
	case scheduledmembership.StepWait:
		return at, false, nil
	case scheduledmembership.StepExpire:
		return time.Time{}, false, p.finishTeamRemoval(job, "expired because it could not run within 24 hours of the scheduled time", true)
	}
	if reason := p.teamRemovalCancelReason(job); reason != "" {
		return time.Time{}, false, p.finishTeamRemoval(job, "cancelled because "+reason, true)
	}
	adminEmail := ""
	if teamRemovalNeedsGoogle(job.Selector, job.Exemptions) {
		if adminEmail, err = p.teamRemovalAdminEmail(); err != nil {
			return time.Time{}, false, err
		}
	}
	if step == scheduledmembership.StepNotify && job.State == scheduledmembership.StatePending {
		if err := p.startTeamRemovalPhase(&job, scheduledmembership.StateNotifying, adminEmail); err != nil {
			return time.Time{}, false, err
		}
	}
	if step == scheduledmembership.StepApply && job.State != scheduledmembership.StateApplying {
		if job.DM && job.State != scheduledmembership.StateNotified {
			job.NoticesSkipped = job.Date != ""
		}
		if err := p.startTeamRemovalPhase(&job, scheduledmembership.StateApplying, adminEmail); err != nil {
			return time.Time{}, false, err
		}
	}
	rules, err := p.teamRemovalRules(job, location, adminEmail)
	if err != nil {
		return time.Time{}, false, err
	}
	messages, err := p.teamRemovalMessages(job, applyAt, location)
	if err != nil {
		return time.Time{}, false, err
	}
	deadline := time.Now().Add(teamRemovalBatchBudget)
	for job.PagesDone < job.PageCount {
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return time.Now(), true, nil
		}
		if err := p.processTeamRemovalPage(&job, rules, adminEmail, messages); err != nil {
			return time.Time{}, false, err
		}
	}
	if job.State == scheduledmembership.StateApplying {
		return time.Time{}, false, p.finishTeamRemoval(job, "completed", false)
	}
	if err := p.deleteScheduledMembershipPages(job.ID); err != nil {
		return time.Time{}, false, err
	}
	p.auditAt(teamRemovalAuditLevel(job), fmt.Sprintf("Scheduled team removal `%s` (team `%s`) sent %d warning direct messages; %d failed, %d exempt, %d unknown Google accounts.",
		job.ID, job.TargetID, job.Notified, job.Failed, job.Kept, job.Unknown))
	job.State, job.PageCount, job.PagesDone, job.Notified, job.Failed, job.Kept, job.Unknown =
		scheduledmembership.StateNotified, 0, 0, 0, 0, 0, 0
	if err := p.saveScheduledMembershipJob(job); err != nil {
		return time.Time{}, false, err
	}
	return time.Now(), true, nil
}

func (p *Plugin) teamRemovalCancelReason(job scheduledmembership.Job) string {
	creator, appErr := p.API.GetUser(job.CreatedBy)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		return ""
	}
	if creator == nil || creator.DeleteAt != 0 || !p.isSystemAdmin(job.CreatedBy) {
		return "its creator is no longer an active system admin"
	}
	team, appErr := p.API.GetTeam(job.TargetID)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		return ""
	}
	if team == nil || team.DeleteAt != 0 {
		return "the team is no longer active"
	}
	return ""
}

// startTeamRemovalPhase stores the candidate pages before the job state that
// refers to them, so an interrupted start is simply repeated.
func (p *Plugin) startTeamRemovalPhase(job *scheduledmembership.Job, state, adminEmail string) error {
	if err := p.deleteScheduledMembershipPages(job.ID); err != nil {
		return err
	}
	candidates, err := p.teamRemovalCandidates(*job, adminEmail)
	if err != nil {
		return err
	}
	pages := 0
	for start := 0; start < len(candidates); start += scheduledMembershipPageSize {
		end := min(start+scheduledMembershipPageSize, len(candidates))
		ids := make([]string, 0, end-start)
		for _, user := range candidates[start:end] {
			ids = append(ids, user.Id)
		}
		data, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		if appErr := p.API.KVSet(scheduledMembershipPageKey(job.ID, pages), data); appErr != nil {
			return fmt.Errorf("save scheduled removal page: %w", appErr)
		}
		pages++
	}
	job.State, job.PageCount, job.PagesDone, job.PageStarted = state, pages, 0, false
	job.Notified, job.Applied, job.Kept, job.Unknown, job.Failed = 0, 0, 0, 0, 0
	return p.saveScheduledMembershipJob(*job)
}

type teamRemovalMessages struct {
	warning string
	removed string
}

func (p *Plugin) teamRemovalMessages(job scheduledmembership.Job, applyAt time.Time, location *time.Location) (teamRemovalMessages, error) {
	var messages teamRemovalMessages
	if !job.DM {
		return messages, nil
	}
	team, appErr := p.API.GetTeam(job.TargetID)
	if appErr != nil || team == nil {
		return messages, fmt.Errorf("load team for direct messages")
	}
	siteURL, err := p.googleGroupsSiteURL()
	if err != nil {
		return messages, err
	}
	contact, err := p.teamRemovalContactMention(job)
	if err != nil {
		return messages, err
	}
	values := map[string]string{
		"team":    googleGroupsTeamLink(team, siteURL),
		"date":    teamRemovalTimeLabel(applyAt, location),
		"contact": contact,
	}
	config := p.getConfiguration()
	messages.warning = scheduledmembership.RenderDM(config.GoogleGroupsTeamRemovalWarningDMText, defaultTeamRemovalWarningDMText, values)
	messages.removed = scheduledmembership.RenderDM(config.GoogleGroupsTeamRemovalDMText, defaultTeamRemovalDMText, values)
	return messages, nil
}

// processTeamRemovalPage marks the page as started before any side effects
// and re-checks each user's membership and exemptions.
func (p *Plugin) processTeamRemovalPage(job *scheduledmembership.Job, rules scheduledmembership.Rules, adminEmail string, messages teamRemovalMessages) error {
	data, appErr := p.API.KVGet(scheduledMembershipPageKey(job.ID, job.PagesDone))
	if appErr != nil {
		return fmt.Errorf("load scheduled removal page: %w", appErr)
	}
	var ids []string
	lookup := p.googleAccountCreationTimeLookup(adminEmail)
	if len(data) > 0 {
		if err := json.Unmarshal(data, &ids); err != nil {
			return fmt.Errorf("decode scheduled removal page: %w", err)
		}
	}
	if !job.PageStarted {
		job.PageStarted = true
		if err := p.saveScheduledMembershipJob(*job); err != nil {
			return err
		}
	}
	applying := job.State == scheduledmembership.StateApplying
	var notified, applied, kept, unknown, failed int
	var firstFailure error
	for _, id := range ids {
		if !p.getConfiguration().ChannelSyncEnabled {
			return fmt.Errorf("Google team and channel operations were disabled")
		}
		user, appErr := p.API.GetUser(id)
		if appErr != nil && appErr.StatusCode != http.StatusNotFound {
			return fmt.Errorf("load user: %w", appErr)
		}
		if user == nil || user.DeleteAt != 0 || user.IsBot || user.Id == job.CreatedBy {
			continue
		}
		member, err := p.teamRemovalMember(job.TargetID, id)
		if err != nil {
			return err
		}
		if !member {
			continue
		}
		decision, err := p.decideTeamRemoval(rules, user, lookup)
		if err != nil {
			return err
		}
		switch decision {
		case teamRemovalKeep:
			kept++
			continue
		case teamRemovalUnknown:
			unknown++
			continue
		}
		if !applying {
			if err := p.sendGoogleGroupsDM(id, messages.warning); err != nil {
				failed++
				if firstFailure == nil {
					firstFailure = err
				}
				continue
			}
			notified++
			continue
		}
		if appErr := p.API.DeleteTeamMember(job.TargetID, id, job.CreatedBy); appErr != nil {
			// A user who left the team after the membership check is not a failure.
			if member, err := p.teamRemovalMember(job.TargetID, id); err == nil && !member {
				continue
			}
			failed++
			if firstFailure == nil {
				firstFailure = fmt.Errorf("remove team member: %s", appErr.Error())
			}
			continue
		}
		applied++
		if job.DM {
			if err := p.sendGoogleGroupsDM(id, messages.removed); err != nil {
				failed++
				if firstFailure == nil {
					firstFailure = err
				}
			}
		}
	}
	if firstFailure != nil {
		p.reportError("Some scheduled team removal operations failed", "job_id", job.ID, "team_id", job.TargetID, "failed", failed, "error", firstFailure)
	}
	job.Notified += notified
	job.Applied += applied
	job.Kept += kept
	job.Unknown += unknown
	job.Failed += failed
	job.PagesDone++
	job.PageStarted = false
	return p.saveScheduledMembershipJob(*job)
}

func teamRemovalAuditLevel(job scheduledmembership.Job) string {
	if job.Selector == scheduledmembership.SelectorAll {
		return auditLarge
	}
	return auditSyncs
}

// finishTeamRemoval deletes a finished job and reports its outcome.
func (p *Plugin) finishTeamRemoval(job scheduledmembership.Job, outcome string, abnormal bool) error {
	if err := p.deleteScheduledMembershipJob(job.ID); err != nil {
		return err
	}
	summary := fmt.Sprintf("Scheduled team removal `%s` (team `%s`, %s) %s: removed %d, exempt %d, unknown Google accounts %d, failed operations %d.",
		job.ID, job.TargetID, teamRemovalSelectorLabel(job), outcome, job.Applied, job.Kept, job.Unknown, job.Failed)
	if job.NoticesSkipped {
		summary += " Warning direct messages were skipped because the removal time was reached first."
	}
	if abnormal {
		p.reportError("Scheduled team removal did not complete", "job_id", job.ID, "team_id", job.TargetID, "outcome", outcome)
	}
	p.auditAt(teamRemovalAuditLevel(job), summary)
	if creator, appErr := p.API.GetUser(job.CreatedBy); appErr == nil && creator != nil && creator.DeleteAt == 0 {
		if err := p.sendGoogleGroupsDM(job.CreatedBy, summary); err != nil {
			p.reportError("Could not notify scheduled team removal creator", "job_id", job.ID, "error", err)
		}
	}
	return nil
}
