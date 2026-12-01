package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

type googleUsergroupSync struct {
	Usergroup     string   `json:"usergroup"`
	GroupEmail    string   `json:"group_email"`
	ExcludedUsers []string `json:"excluded_users"`
}

type usergroupChanges struct {
	usergroup string
	groupID   string
	add       []*model.User
	remove    []*model.User
}

const usergroupReportKeyPrefix = "google_usergroup_report_"
const usergroupDailySyncDateKey = "google_usergroup_daily_sync_date"

func nextGoogleUsergroupSyncRun(now time.Time, location *time.Location) time.Time {
	local := now.In(location)
	next := time.Date(local.Year(), local.Month(), local.Day(), 17, 23, 0, 0, location)
	if !next.After(now) {
		next = time.Date(local.Year(), local.Month(), local.Day()+1, 17, 23, 0, 0, location)
	}
	return next
}

func (p *Plugin) runGoogleUsergroupSyncWorker(ctx context.Context, wake <-chan struct{}, location *time.Location, nextDaily time.Time) {
	pending := true
	dailyDue := false
	var retryAt time.Time
	for {
		if config := p.getConfiguration(); !config.Enabled || !config.UsergroupSyncEnabled {
			woken, ok := worker.Wait(ctx, wake, 30*time.Second)
			if !ok {
				return
			}
			if woken {
				pending = true
				retryAt = time.Time{}
			}
			continue
		}
		now := time.Now()
		if !now.Before(nextDaily) {
			dailyDue = true
		}
		if (pending || dailyDue) && (retryAt.IsZero() || !now.Before(retryAt)) {
			date := ""
			if dailyDue {
				date = nextDaily.Format("2006-01-02")
			}
			if err := p.runLockedGoogleUsergroupSyncs(ctx, date, pending); err != nil {
				if ctx.Err() != nil {
					return
				}
				p.reportError("Scheduled Google usergroup sync failed", "error", err.Error())
				retryAt = time.Now().Add(time.Minute)
			} else {
				pending = false
				retryAt = time.Time{}
				if dailyDue {
					dailyDue = false
					nextDaily = nextGoogleUsergroupSyncRun(time.Now(), location)
				}
			}
			continue
		}
		deadline := nextDaily
		if dailyDue || (!retryAt.IsZero() && retryAt.Before(deadline)) {
			deadline = retryAt
		}
		woken, ok := worker.Wait(ctx, wake, time.Until(deadline))
		if !ok {
			return
		}
		if woken {
			pending = true
			retryAt = time.Time{}
		}
	}
}

func (p *Plugin) runLockedGoogleUsergroupSyncs(ctx context.Context, dailyDate string, immediate bool) error {
	lock, err := cluster.NewMutex(p.API, "google_groups_sync")
	if err != nil {
		return fmt.Errorf("create Google Group sync lock: %w", err)
	}
	if err := lock.LockWithContext(ctx); err != nil {
		return fmt.Errorf("lock Google Group syncs: %w", err)
	}
	defer lock.Unlock()

	dailyPending := dailyDate != ""
	if dailyPending {
		saved, appErr := p.API.KVGet(usergroupDailySyncDateKey)
		if appErr != nil {
			return fmt.Errorf("read usergroup sync date: %w", appErr)
		}
		if len(saved) > 0 {
			if _, err := time.Parse("2006-01-02", string(saved)); err != nil {
				return fmt.Errorf("invalid saved usergroup sync date: %w", err)
			}
		}
		dailyPending = string(saved) < dailyDate
	}
	if !dailyPending && !immediate {
		return nil
	}
	if err := p.runGoogleUsergroupSyncs(ctx); err != nil {
		return err
	}
	if dailyPending {
		if appErr := p.API.KVSet(usergroupDailySyncDateKey, []byte(dailyDate)); appErr != nil {
			return fmt.Errorf("save usergroup sync date: %w", appErr)
		}
	}
	return nil
}

func validateGoogleUsergroupSyncs(syncs []googleUsergroupSync) error {
	seen := make(map[string]bool)
	for i, sync := range syncs {
		name, ok := strings.CutPrefix(sync.Usergroup, "@")
		if !ok || name == "" || (&model.Group{Name: &name}).IsValidName() != nil {
			return fmt.Errorf("entry %d: specify a valid @usergroup", i+1)
		}
		if seen[name] {
			return fmt.Errorf("entry %d: duplicate usergroup %s", i+1, sync.Usergroup)
		}
		seen[name] = true
		if err := validateFysiksektionenEmail(sync.GroupEmail); err != nil {
			return fmt.Errorf("entry %d: %w", i+1, err)
		}
		for _, userID := range sync.ExcludedUsers {
			if !model.IsValidId(userID) {
				return fmt.Errorf("entry %d: invalid excluded user ID", i+1)
			}
		}
	}
	return nil
}

func (p *Plugin) runGoogleUsergroupSyncs(ctx context.Context) error {
	config := p.getConfiguration()
	if !config.Enabled || !config.UsergroupSyncEnabled {
		return fmt.Errorf("Google usergroup sync is disabled")
	}
	if len(config.GoogleGroupsUsergroupSyncs) == 0 {
		if config.GoogleGroupsUsergroupSyncReportOnly {
			if err := p.updateUsergroupReport(ctx, config, nil); err != nil {
				p.reportError("Google usergroup report failed", "error", err.Error())
				return err
			}
		}
		return nil
	}
	if err := validateGoogleUsergroupSyncs(config.GoogleGroupsUsergroupSyncs); err != nil {
		p.reportError("Invalid Google usergroup sync configuration", "error", err.Error())
		return err
	}
	adminEmail := strings.TrimSpace(config.GoogleGroupsSyncAdminEmail)
	normalizedAdmin, ok := p.googleOrganizationEmail(adminEmail)
	if !ok || !strings.EqualFold(adminEmail, normalizedAdmin) {
		p.reportError("Google usergroup sync requires a valid admin email")
		return fmt.Errorf("Google usergroup sync requires a valid admin email")
	}
	var result error
	var changes []usergroupChanges
	for _, sync := range config.GoogleGroupsUsergroupSyncs {
		if err := ctx.Err(); err != nil {
			return errors.Join(result, err)
		}
		if p.getConfiguration() != config {
			return errors.Join(result, fmt.Errorf("configuration changed during sync"))
		}
		var err error
		if config.GoogleGroupsUsergroupSyncReportOnly {
			var change usergroupChanges
			change, err = p.googleUsergroupChanges(sync, adminEmail)
			if err == nil && (len(change.add) > 0 || len(change.remove) > 0) {
				changes = append(changes, change)
			}
		} else {
			err = p.syncGoogleUsergroup(ctx, config, sync, adminEmail)
		}
		if err != nil {
			p.reportError("Google usergroup sync failed", "usergroup", sync.Usergroup, "group", sync.GroupEmail, "error", err.Error())
			result = errors.Join(result, fmt.Errorf("%s: %w", sync.Usergroup, err))
		}
	}
	if result == nil && config.GoogleGroupsUsergroupSyncReportOnly {
		if err := p.updateUsergroupReport(ctx, config, changes); err != nil {
			p.reportError("Google usergroup report failed", "error", err.Error())
			return err
		}
	}
	return result
}

func (p *Plugin) syncGoogleUsergroup(ctx context.Context, config *configuration, sync googleUsergroupSync, adminEmail string) (result error) {
	changes, err := p.googleUsergroupChanges(sync, adminEmail)
	if err != nil {
		return err
	}
	added, removed := 0, 0
	defer func() {
		if added > 0 || removed > 0 {
			p.auditAt(auditAll, fmt.Sprintf("Google usergroup `%s` synchronized from `%s`: %d additions, %d removals, incomplete=%t.", sync.Usergroup, sync.GroupEmail, added, removed, result != nil))
		}
	}()
	checkActive := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if p.getConfiguration() != config {
			return fmt.Errorf("configuration changed during sync")
		}
		return nil
	}
	for _, user := range changes.add {
		if err := checkActive(); err != nil {
			return err
		}
		if _, addErr := p.API.UpsertGroupMember(changes.groupID, user.Id); addErr != nil {
			return fmt.Errorf("add user %s: %s", user.Id, addErr.Error())
		}
		added++
	}
	for _, user := range changes.remove {
		if err := checkActive(); err != nil {
			return err
		}
		if _, removeErr := p.API.DeleteGroupMember(changes.groupID, user.Id); removeErr != nil {
			return fmt.Errorf("remove user %s: %s", user.Id, removeErr.Error())
		}
		removed++
	}
	return nil
}

func (p *Plugin) googleUsergroupChanges(sync googleUsergroupSync, adminEmail string) (usergroupChanges, error) {
	change := usergroupChanges{usergroup: sync.Usergroup}
	group, appErr := p.API.GetGroupByName(strings.TrimPrefix(sync.Usergroup, "@"))
	if appErr != nil {
		return change, fmt.Errorf("find usergroup: %s", appErr.Error())
	}
	if group == nil || group.Id == "" || group.DeleteAt != 0 {
		return change, fmt.Errorf("usergroup is unavailable")
	}
	change.groupID = group.Id
	snapshot, err := p.googleGroupSnapshot(sync.GroupEmail, adminEmail, true)
	if err != nil {
		return change, fmt.Errorf("read Google group: %w", err)
	}
	desired := make(map[string]*model.User)
	for _, member := range snapshot.Members {
		if member.Type == "" || (strings.EqualFold(member.Type, "USER") && member.Email == "") {
			return change, fmt.Errorf("Google group returned an invalid member")
		}
		if !strings.EqualFold(member.Type, "USER") || p.isGoogleFallbackEmail(member.Email) {
			continue
		}
		user, lookupErr := p.googleGroupMattermostUser(member.Email)
		if lookupErr != nil {
			if lookupErr.StatusCode == http.StatusNotFound {
				continue
			}
			return change, fmt.Errorf("find Mattermost user %q: %s", member.Email, lookupErr.Error())
		}
		if user == nil || user.Id == "" {
			return change, fmt.Errorf("invalid Mattermost user for %q", member.Email)
		}
		if user.DeleteAt == 0 && !slices.Contains(sync.ExcludedUsers, user.Id) {
			desired[user.Id] = user
		}
	}
	existing := make(map[string]*model.User)
	const pageSize = 200
	for page := 0; ; page++ {
		users, listErr := p.API.GetGroupMemberUsers(group.Id, page, pageSize)
		if listErr != nil {
			return change, fmt.Errorf("list usergroup members: %s", listErr.Error())
		}
		for _, user := range users {
			if user == nil || user.Id == "" {
				return change, fmt.Errorf("invalid usergroup member")
			}
			existing[user.Id] = user
		}
		if len(users) < pageSize {
			break
		}
	}
	for userID, user := range desired {
		if existing[userID] == nil {
			change.add = append(change.add, user)
		}
	}
	for userID, user := range existing {
		if desired[userID] == nil {
			change.remove = append(change.remove, user)
		}
	}
	return change, nil
}

func (p *Plugin) updateUsergroupReport(ctx context.Context, config *configuration, changes []usergroupChanges) error {
	if !model.IsValidId(config.GoogleGroupsUsergroupSyncReportChannelID) {
		return fmt.Errorf("usergroup report channel must be a valid channel ID")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.getConfiguration() != config {
		return fmt.Errorf("configuration changed during sync")
	}
	message := "No User Groups need updating."
	if len(changes) > 0 {
		slices.SortFunc(changes, func(a, b usergroupChanges) int { return strings.Compare(a.usergroup, b.usergroup) })
		var sections []string
		for _, change := range changes {
			var lists [2][]string
			for i, users := range [][]*model.User{change.add, change.remove} {
				for _, user := range users {
					if user.Username == "" {
						return fmt.Errorf("missing username for user %s", user.Id)
					}
					lists[i] = append(lists[i], "@"+user.Username)
				}
				slices.Sort(lists[i])
			}
			sections = append(sections, fmt.Sprintf("%s\n- Add: %s\n- Remove: %s", change.usergroup, strings.Join(lists[0], ", "), strings.Join(lists[1], ", ")))
		}
		message = fmt.Sprintf("@channel %d User Groups need updating. They can be updated on desktop in :mamo_products_button: => User Groups.\n\nThe required operations are:\n```\n%s\n```", len(changes), strings.Join(sections, "\n\n"))
	}
	key := usergroupReportKeyPrefix + config.GoogleGroupsUsergroupSyncReportChannelID
	postID, appErr := p.API.KVGet(key)
	if appErr != nil {
		return fmt.Errorf("read usergroup report ID: %w", appErr)
	}
	if len(postID) > 0 {
		post, getErr := p.API.GetPost(string(postID))
		if getErr != nil && getErr.StatusCode != http.StatusNotFound {
			return fmt.Errorf("get usergroup report: %w", getErr)
		}
		if getErr == nil && post == nil {
			return fmt.Errorf("get usergroup report: no post returned")
		}
		if getErr == nil && post.DeleteAt == 0 {
			if post.ChannelId != config.GoogleGroupsUsergroupSyncReportChannelID || post.UserId != p.pluginBot.UserId {
				return fmt.Errorf("saved usergroup report is not owned by the plugin bot in the configured channel")
			}
			if post.Message == message {
				return nil
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if p.getConfiguration() != config {
				return fmt.Errorf("configuration changed during sync")
			}
			post.Message = message
			if _, updateErr := p.API.UpdatePost(post); updateErr != nil {
				return fmt.Errorf("update usergroup report: %w", updateErr)
			}
			return nil
		}
	}
	if len(changes) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.getConfiguration() != config {
		return fmt.Errorf("configuration changed during sync")
	}
	post, createErr := p.API.CreatePost(&model.Post{
		UserId: p.pluginBot.UserId, ChannelId: config.GoogleGroupsUsergroupSyncReportChannelID, Message: message,
	})
	if createErr != nil {
		return fmt.Errorf("create usergroup report: %w", createErr)
	}
	if post == nil || post.Id == "" {
		return fmt.Errorf("created usergroup report has no ID")
	}
	if saveErr := p.API.KVSet(key, []byte(post.Id)); saveErr != nil {
		if deleteErr := p.API.DeletePost(post.Id); deleteErr != nil {
			return errors.Join(fmt.Errorf("save usergroup report ID: %w", saveErr), fmt.Errorf("delete unsaved usergroup report %s: %w", post.Id, deleteErr))
		}
		return fmt.Errorf("save usergroup report ID: %w", saveErr)
	}
	return nil
}
