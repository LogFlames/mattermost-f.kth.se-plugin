package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/kvutil"
	"github.com/mattermost/mattermost/server/public/model"
)

// Failed jobs back off for 2^attempts seconds, capped at 256 s. Twenty attempts
// keep retrying through roughly an hour (~55 min) of outage before dropping.
const maxCategoryJobAttempts = 20

func categoryJobKind(job *categoryJob) string {
	switch {
	case job.Action == categoryCleanupSweep:
		return "team cleanup member"
	case job.Action == categoryCleanupArchive:
		return "archived channel cleanup"
	case job.Action == categoryCleanupLeave:
		return "channel leave cleanup"
	case job.ChannelID == "":
		return "team"
	case job.ParentKey != "":
		return "team channel"
	case job.TeamJoin:
		return "team join placement"
	case job.FixedScope:
		return "member placement"
	default:
		return "default category change"
	}
}

// dropCategoryJob stops retrying an exhausted job. Children of a team request
// stay durable as dropped so the parent still reports, and counts them as
// incomplete; a dropped parent removes its children so none are orphaned.
func (p *Plugin) dropCategoryJob(key string, job *categoryJob, cause error) {
	operation := fmt.Sprintf("Category synchronization (%s) was dropped after %d failed attempts", categoryJobKind(job), job.Attempts)
	if job.ChannelID != "" || job.Action == categoryCleanupLeave {
		operation += fmt.Sprintf(" with %d member(s) unprocessed", len(job.Pending))
	}
	if job.Moved+job.Created+job.Deleted > 0 {
		operation += fmt.Sprintf("; it was partially applied (%d sidebar moves, %d categories created, %d deleted)", job.Moved, job.Created, job.Deleted)
	}
	if job.ChannelID == "" && job.Action == "" && !job.Reported {
		operation += "; some channels may already have been synchronized"
	} else if job.Reported {
		operation += "; its completion report was already sent"
	}
	if job.ParentKey != "" {
		data, appErr := p.API.KVGet(job.ParentKey)
		if appErr != nil {
			p.reportError("Read category synchronization parent failed", "channel_id", job.ChannelID, "team_id", job.TeamID, "error", appErr)
			return
		}
		if len(data) != 0 {
			job.Done, job.Dropped, job.NextAttempt = true, true, 0
			if err := p.saveCategoryJob(key, job); err != nil {
				p.reportError("Save dropped category job failed", "channel_id", job.ChannelID, "team_id", job.TeamID, "error", err)
				return
			}
			p.reportError(operation+"; the team report will list it as incomplete. Admins can re-run it from the admin dashboard",
				"channel_id", job.ChannelID, "team_id", job.TeamID, "user_id", job.UserID, "error", cause)
			return
		}
	}
	if job.ChannelID == "" && job.Action == "" {
		children, err := kvutil.ListKeys(p.API, key+"_", categoryPageSize)
		if err != nil {
			p.reportError("List dropped category job children failed", "team_id", job.TeamID, "error", err)
			return
		}
		for _, childKey := range children {
			if appErr := p.API.KVDelete(childKey); appErr != nil {
				p.reportError("Delete dropped category job children failed", "team_id", job.TeamID, "error", appErr)
				return
			}
		}
	}
	if appErr := p.API.KVDelete(key); appErr != nil {
		p.reportError("Delete dropped category job failed", "channel_id", job.ChannelID, "team_id", job.TeamID, "error", appErr)
		return
	}
	recovery := "Admins can re-run synchronization from the admin dashboard"
	if job.Action == categoryCleanupLeave {
		recovery = "Affected users may need to remove their empty sidebar categories manually"
	}
	p.reportError(operation+". "+recovery,
		"channel_id", job.ChannelID, "team_id", job.TeamID, "user_id", job.UserID, "error", cause)
}

func (p *Plugin) runCategoryJobs(ctx context.Context) {
	if err := p.checkCategoryJob(ctx, &categoryJob{}); err != nil {
		return
	}
	p.flushCategoryDirtyJobs(ctx)
	// Snapshot the keys before deleting any: deleting while using offset-based
	// KV pagination would skip entries. New hooks are picked up on the next tick.
	keys, err := kvutil.ListKeys(p.API, categoryJobPrefix, categoryPageSize)
	if err != nil {
		p.reportError("List category jobs failed", "error", err)
		return
	}
	rest := &categoryREST{plugin: p}
	defer rest.close()
	for _, key := range keys {
		if ctx.Err() != nil {
			return
		}
		if config := p.getConfiguration(); !config.CategoriesEnabled {
			return
		}
		data, appErr := p.API.KVGet(key)
		if appErr != nil {
			p.reportError("Read category job failed", "error", appErr)
			continue
		}
		if len(data) == 0 {
			continue
		}
		var job categoryJob
		if err := json.Unmarshal(data, &job); err != nil {
			p.reportError("Invalid category job", "key", key, "error", err)
			continue
		}
		if job.TeamJoin && !p.getConfiguration().TeamJoinCategories_OnOffBool {
			continue
		}
		if job.Done || time.Now().UnixMilli() < job.NextAttempt {
			continue
		}
		done, err := p.runCategoryJob(ctx, rest, key, &job)
		if errors.Is(err, errCategoryPaused) || ctx.Err() != nil {
			return
		}
		if done && err == nil && job.ParentKey != "" {
			// Retain each child's totals until its parent has reported. This also
			// prevents a repeated search page from replaying completed children.
			job.Done = true
			err = p.saveCategoryJob(key, &job)
			done = false
		}
		if err != nil {
			job.Attempts++
			if job.Attempts >= maxCategoryJobAttempts {
				p.dropCategoryJob(key, &job, err)
				continue
			}
			p.reportError("Category synchronization will retry", "channel_id", job.ChannelID, "team_id", job.TeamID, "error", err)
			job.NextAttempt = time.Now().Add(time.Second * time.Duration(1<<min(job.Attempts, 8))).UnixMilli()
			if saveErr := p.saveCategoryJob(key, &job); saveErr != nil {
				p.reportError("Save category retry failed", "error", saveErr)
			}
		} else if done {
			if appErr := p.API.KVDelete(key); appErr != nil {
				p.reportError("Delete completed category job failed", "error", appErr)
			}
		}
	}
}

func (p *Plugin) runCategoryJob(ctx context.Context, rest *categoryREST, key string, job *categoryJob) (bool, error) {
	if err := p.checkCategoryJob(ctx, job); err != nil {
		return false, err
	}
	if job.Action != "" {
		return p.runCategoryCleanupJob(ctx, rest, key, job)
	}
	if job.ChannelID == "" {
		if job.Scanned {
			return p.finishTeamCategoryJob(key, job)
		}
		if job.Cleaning {
			return p.queueTeamCategoryCleanupJobs(ctx, key, job)
		}
		return p.queueTeamCategoryJobs(ctx, rest, key, job)
	}
	channel, appErr := p.API.GetChannel(job.ChannelID)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return true, nil
		}
		return false, appErr
	}
	if channel.DeleteAt != 0 {
		return true, nil
	}
	// Commands only affect channels that still belong to the requested team and
	// still have a default. Hook jobs must also handle explicitly clearing it.
	if job.TeamID != "" && (channel.TeamId != job.TeamID || channel.DefaultCategoryName == "" ||
		(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate)) {
		return true, nil
	}
	if !job.Confirmed {
		// The hook runs BEFORE persistence, and another plugin can still reject
		// the change. Never use a proposed category as if it were committed.
		// Two successful updates can share a millisecond timestamp.
		if channel.DefaultCategoryName != job.NewName || channel.UpdateAt < job.OldUpdateAt {
			return time.Now().UnixMilli()-job.CreatedAt > time.Minute.Milliseconds(), nil
		}
		job.Confirmed = true
	}
	if channel.DefaultCategoryName != job.NewName {
		if job.FixedScope {
			return true, nil
		}
		// A confirmed job may have partially run before a newer change. Resume
		// against the latest committed default, retaining pending cleanup IDs.
		job.NewName = channel.DefaultCategoryName
		job.Page = 0
		job.Scanned = false
	}
	if err := p.saveCategoryJob(key, job); err != nil {
		return false, err
	}

	// Retry failed users first. Take a snapshot because successful users are
	// removed from Pending and newly fetched members are added below.
	users := make([]string, 0, len(job.Pending))
	for userID := range job.Pending {
		users = append(users, userID)
	}
	sort.Strings(users)
	var failures error
	process := func(userID string) error {
		if err := p.checkCategoryJob(ctx, job); err != nil {
			return err
		}
		current, err := p.API.GetChannel(job.ChannelID)
		if err != nil {
			return err
		}
		if current.DefaultCategoryName != job.NewName || current.DeleteAt != 0 {
			return errors.New("channel changed during category synchronization")
		}
		if err := p.syncMemberCategory(ctx, rest, key, job, channel.TeamId, userID); err != nil {
			failures = errors.Join(failures, fmt.Errorf("user %s: %w", userID, err))
			return nil
		}
		delete(job.Pending, userID)
		return nil
	}
	for start := 0; start < len(users); start += categoryPageSize {
		end := min(start+categoryPageSize, len(users))
		for _, userID := range users[start:end] {
			if err := process(userID); err != nil {
				return false, err
			}
		}
		if err := p.saveCategoryJob(key, job); err != nil {
			return false, err
		}
	}
	if job.Scanned {
		return len(job.Pending) == 0, failures
	}
	for {
		if err := p.checkCategoryJob(ctx, job); err != nil {
			return false, err
		}
		members, err := p.API.GetChannelMembers(job.ChannelID, job.Page, categoryPageSize)
		if err != nil {
			return false, err
		}
		batch := make([]string, 0, len(members))
		for _, member := range members {
			if _, pending := job.Pending[member.UserId]; pending {
				continue
			}
			job.Pending[member.UserId] = nil
			batch = append(batch, member.UserId)
		}
		// Record a bounded page of members before any sidebar mutation. If the
		// worker stops mid-page, the page is safely replayed from this checkpoint.
		if len(batch) > 0 {
			for _, userID := range batch {
				if err := p.prepareMemberCategoryCleanup(job, channel.TeamId, userID); err != nil {
					return false, fmt.Errorf("prepare cleanup for user %s: %w", userID, err)
				}
			}
			if err := p.saveCategoryJob(key, job); err != nil {
				return false, err
			}
			for _, userID := range batch {
				if err := process(userID); err != nil {
					return false, err
				}
			}
		}
		if len(members) < categoryPageSize {
			job.Scanned = true
			if err := p.saveCategoryJob(key, job); err != nil {
				return false, err
			}
			return len(job.Pending) == 0, failures
		}
		job.Page++
		if err := p.saveCategoryJob(key, job); err != nil {
			return false, err
		}
	}
}

func (p *Plugin) queueTeamCategoryJobs(ctx context.Context, rest *categoryREST, key string, job *categoryJob) (bool, error) {
	if err := rest.ensureSession(); err != nil {
		return false, err
	}
	perPage := categoryPageSize
	result, _, err := rest.client.SearchAllChannelsPaged(ctx, &model.ChannelSearch{
		TeamIds: []string{job.TeamID}, Public: true, Private: true, IncludeDeleted: true,
		Page: &job.Page, PerPage: &perPage,
	})
	if err != nil {
		return false, err
	}
	for _, channel := range result.Channels {
		if err := p.checkCategoryJob(ctx, job); err != nil {
			return false, err
		}
		if channel.TeamId != job.TeamID || channel.DefaultCategoryName == "" ||
			(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
			continue
		}
		if channel.DeleteAt != 0 {
			if job.Archived == nil {
				job.Archived = make(map[string]string)
			}
			job.Archived[channel.Id] = channel.DefaultCategoryName
			continue
		}
		// Retrying a partially queued page must not overwrite a child's progress.
		childKey := key + "_" + channel.Id
		if data, appErr := p.API.KVGet(childKey); appErr != nil {
			return false, appErr
		} else if len(data) != 0 {
			continue
		}
		child := &categoryJob{
			TeamID: job.TeamID, ChannelID: channel.Id, NewName: channel.DefaultCategoryName,
			CreatedAt: time.Now().UnixMilli(), Confirmed: true, Pending: make(map[string][]string),
		}
		if job.RequesterID != "" {
			child.ParentKey = key
		}
		if err := p.saveCategoryJob(childKey, child); err != nil {
			return false, err
		}
	}
	if len(result.Channels) < perPage {
		if job.RequesterID == "" {
			return true, nil // Jobs queued before completion reports were added.
		}
		job.Scanned = true
	} else {
		job.Page++
	}
	return false, p.saveCategoryJob(key, job)
}

func (p *Plugin) finishTeamCategoryJob(key string, job *categoryJob) (bool, error) {
	var children []string
	var channels, moved, created, deleted, dropped int
	// Snapshot before deleting; completed children remain durable until the
	// report is saved, so aggregation can be retried without double counting.
	keys, err := kvutil.ListKeys(p.API, key+"_", categoryPageSize)
	if err != nil {
		return false, err
	}
	for _, childKey := range keys {
		children = append(children, childKey)
		if job.Reported {
			continue
		}
		data, appErr := p.API.KVGet(childKey)
		if appErr != nil {
			return false, appErr
		}
		var child categoryJob
		if err := json.Unmarshal(data, &child); err != nil {
			return false, err
		}
		if !child.Done {
			return false, nil
		}
		if child.Dropped {
			dropped++
		}
		if child.Moved > 0 {
			channels++
		}
		moved += child.Moved
		created += child.Created
		deleted += child.Deleted
	}
	if !job.Reported && !job.Cleaning && len(job.Archived) > 0 {
		job.Cleaning = true
		job.Scanned = false
		job.Page = 0
		return false, p.saveCategoryJob(key, job)
	}
	if !job.Reported {
		outcome := "complete"
		if dropped > 0 {
			outcome = fmt.Sprintf("partial: %d jobs were dropped after repeated failures; check the error channel and re-run synchronization", dropped)
		}
		post := p.API.SendEphemeralPost(job.RequesterID, &model.Post{
			Id: strings.TrimPrefix(key, categoryJobPrefix), UserId: p.pluginBot.UserId, ChannelId: job.ReplyChannelID,
			Type:    model.PostTypeEphemeral,
			Message: fmt.Sprintf("Category synchronization %s.\n- Channels moved: %d (%d member sidebar moves)\n- Categories created: %d\n- Categories deleted: %d", outcome, channels, moved, created, deleted),
		})
		if post == nil {
			return false, errors.New("could not send category synchronization report")
		}
		job.Reported = true
		if err := p.saveCategoryJob(key, job); err != nil {
			return false, err
		}
		p.audit(fmt.Sprintf("Category synchronization requested by user `%s` in team `%s` finished with %d dropped jobs: %d moves, %d categories created, %d deleted.", job.RequesterID, job.TeamID, dropped, moved, created, deleted))
	}
	for _, childKey := range children {
		if appErr := p.API.KVDelete(childKey); appErr != nil {
			return false, appErr
		}
	}
	return true, nil
}
