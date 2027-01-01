package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/googlehttp"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/kvutil"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/scheduledmembership"
	"github.com/mattermost/mattermost/server/public/model"
)

const (
	scheduledMembershipJobPrefix  = "google_group_scheduled_membership_job_"
	scheduledMembershipPagePrefix = "google_group_scheduled_membership_page_"
	scheduledMembershipPageSize   = 100

	defaultTeamRemovalWarningDMText = "You will be removed from the team {{team}} on {{date}}. If you should remain a member, contact {{contact}}."
	defaultTeamRemovalDMText        = "You have been removed from the team {{team}}. If you should be a member, contact {{contact}} to be added again."
)

var errScheduledMembershipJobNotFound = errors.New("scheduled removal not found")

func validateTeamRemovalSettings(config *configuration) error {
	if _, _, err := scheduledmembership.ParseClock(teamRemovalClock(config)); err != nil {
		return fmt.Errorf("scheduled team removal time: %w", err)
	}
	if err := scheduledmembership.ValidateDMText(config.GoogleGroupsTeamRemovalWarningDMText, "{{team}}", "{{date}}", "{{contact}}"); err != nil {
		return fmt.Errorf("scheduled team removal warning DM %w", err)
	}
	if err := scheduledmembership.ValidateDMText(config.GoogleGroupsTeamRemovalDMText, "{{team}}", "{{contact}}"); err != nil {
		return fmt.Errorf("scheduled team removal DM %w", err)
	}
	return nil
}

func teamRemovalClock(config *configuration) string {
	if clock := strings.TrimSpace(config.GoogleGroupsTeamRemovalTime); clock != "" {
		return clock
	}
	return scheduledmembership.DefaultClock
}

// teamRemovalTime returns when a job applies, using the current configured time.
func (p *Plugin) teamRemovalTime(job scheduledmembership.Job, location *time.Location) (time.Time, error) {
	if job.Date == "" {
		return time.UnixMilli(job.CreatedAt), nil
	}
	config := p.getConfiguration()
	if config.teamRemovalSettingsError != nil {
		return time.Time{}, config.teamRemovalSettingsError
	}
	return scheduledmembership.ScheduledTime(job.Date, teamRemovalClock(config), location)
}

func scheduledMembershipJobKey(id string) string {
	return scheduledMembershipJobPrefix + id
}

func scheduledMembershipPageKey(id string, page int) string {
	return scheduledMembershipPagePrefix + id + "_" + strconv.Itoa(page)
}

func (p *Plugin) loadScheduledMembershipJob(id string) (scheduledmembership.Job, error) {
	var job scheduledmembership.Job
	if !model.IsValidId(id) {
		return job, errScheduledMembershipJobNotFound
	}
	data, appErr := p.API.KVGet(scheduledMembershipJobKey(id))
	if appErr != nil {
		return job, fmt.Errorf("load scheduled removal: %w", appErr)
	}
	if len(data) == 0 {
		return job, errScheduledMembershipJobNotFound
	}
	if err := json.Unmarshal(data, &job); err != nil {
		return job, fmt.Errorf("decode scheduled removal %q: %w", id, err)
	}
	if job.ID != id {
		return job, fmt.Errorf("scheduled removal %q does not match its key", id)
	}
	return job, nil
}

func (p *Plugin) saveScheduledMembershipJob(job scheduledmembership.Job) error {
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	if appErr := p.API.KVSet(scheduledMembershipJobKey(job.ID), data); appErr != nil {
		return fmt.Errorf("save scheduled removal: %w", appErr)
	}
	return nil
}

func (p *Plugin) scheduledMembershipJobs() ([]scheduledmembership.Job, error) {
	keys, err := kvutil.ListKeys(p.API, scheduledMembershipJobPrefix, 100)
	if err != nil {
		return nil, err
	}
	jobs := make([]scheduledmembership.Job, 0, len(keys))
	for _, key := range keys {
		job, err := p.loadScheduledMembershipJob(strings.TrimPrefix(key, scheduledMembershipJobPrefix))
		if errors.Is(err, errScheduledMembershipJobNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].CreatedAt < jobs[j].CreatedAt })
	return jobs, nil
}

func (p *Plugin) deleteScheduledMembershipPages(id string) error {
	keys, err := kvutil.ListKeys(p.API, scheduledMembershipPagePrefix+id+"_", 100)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if appErr := p.API.KVDelete(key); appErr != nil {
			return fmt.Errorf("delete scheduled removal page: %w", appErr)
		}
	}
	return nil
}

func (p *Plugin) deleteScheduledMembershipJob(id string) error {
	if err := p.deleteScheduledMembershipPages(id); err != nil {
		return err
	}
	if appErr := p.API.KVDelete(scheduledMembershipJobKey(id)); appErr != nil {
		return fmt.Errorf("delete scheduled removal: %w", appErr)
	}
	return nil
}

func (p *Plugin) teamRemovalAdminEmail() (string, error) {
	email, ok := p.googleOrganizationEmail(p.getConfiguration().GoogleGroupsSyncAdminEmail)
	if !ok {
		return "", fmt.Errorf("configure a valid delegated administrator e-mail in plugin settings")
	}
	return email, nil
}

func teamRemovalNeedsGoogle(selector string, items []scheduledmembership.Item) bool {
	if teamRemovalSelectsGoogleGroup(selector) {
		return true
	}
	for _, item := range items {
		if item.Kind == scheduledmembership.KindGroup || item.Kind == scheduledmembership.KindGoogleCreationTime {
			return true
		}
	}
	return false
}

// googleGroupUserEmails returns the organization addresses of a group's
// direct and nested user members.
func (p *Plugin) googleGroupUserEmails(groupEmail, adminEmail string) (map[string]bool, error) {
	snapshot, err := p.googleDirectoryGroupSnapshot(groupEmail, adminEmail, true)
	if err != nil {
		return nil, err
	}
	emails := make(map[string]bool, len(snapshot.Members))
	for _, member := range snapshot.Members {
		if member.Email == "" || !strings.EqualFold(member.Type, "USER") {
			continue
		}
		email, ok := p.googleOrganizationEmail(member.Email)
		if !ok {
			email = strings.TrimSpace(member.Email)
		}
		emails[strings.ToLower(email)] = true
	}
	return emails, nil
}

// missingExemptGroupError reports an allowed exempt group that does not exist.
type missingExemptGroupError struct {
	group string
	err   error
}

func (e *missingExemptGroupError) Error() string {
	return fmt.Sprintf("exempt Google Group %q does not exist yet: %v", e.group, e.err)
}

func (e *missingExemptGroupError) Unwrap() error { return e.err }

func googleGroupMissing(err error) bool {
	var apiErr *googlehttp.APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// teamRemovalRules loads exemptions. Group reads use the delegated
// administrator; a failed read is returned so that nobody is removed. With
// preview, allowed missing groups are skipped and returned instead, because the
// worker must wait for them.
func (p *Plugin) teamRemovalRules(job scheduledmembership.Job, location *time.Location, adminEmail string, preview bool) (scheduledmembership.Rules, []string, error) {
	var missing []string
	rules := scheduledmembership.Rules{
		UserIDs:           map[string]bool{job.CreatedBy: true},
		GroupMemberEmails: map[string]bool{},
	}
	if job.ContactUserID != "" {
		rules.UserIDs[job.ContactUserID] = true
	}
	for _, item := range job.Exemptions {
		switch item.Kind {
		case scheduledmembership.KindUser:
			rules.UserIDs[item.Value] = true
		case scheduledmembership.KindGroup:
			emails, err := p.googleGroupUserEmails(item.Value, adminEmail)
			if preview && item.AllowMissing && googleGroupMissing(err) {
				missing = append(missing, item.Value)
				continue
			}
			if item.AllowMissing && googleGroupMissing(err) {
				return rules, missing, &missingExemptGroupError{group: item.Value, err: err}
			}
			if err != nil {
				return rules, missing, fmt.Errorf("read exempt Google Group %q: %w", item.Value, err)
			}
			for email := range emails {
				rules.GroupMemberEmails[email] = true
			}
		case scheduledmembership.KindMattermostCreatedAt, scheduledmembership.KindGoogleCreationTime:
			if err := rules.AddDate(item.Kind, item.Value, location); err != nil {
				return rules, missing, err
			}
		default:
			return rules, missing, fmt.Errorf("unknown exemption %q", item.Kind)
		}
	}
	return rules, missing, nil
}

// googleAccountCreationTime returns false if the account does not exist.
func (p *Plugin) googleAccountCreationTime(adminEmail, email string) (time.Time, bool, error) {
	var user struct {
		CreationTime string `json:"creationTime"`
	}
	endpoint := googleDirectoryURL + "/users/" + url.PathEscape(email) + "?projection=basic&viewType=admin_view"
	if err := p.googleRequest(googleGroupsSyncServiceAccountKey, adminEmail, http.MethodGet, endpoint, nil, &user); err != nil {
		var apiErr *googlehttp.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, err
	}
	created, err := time.Parse(time.RFC3339, user.CreationTime)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("Google returned an invalid account creation time")
	}
	return created, true, nil
}

// googleCreationTimeLookup returns false if the Google account does not exist.
type googleCreationTimeLookup func(email string) (time.Time, bool, error)

func (p *Plugin) googleAccountCreationTimeLookup(adminEmail string) googleCreationTimeLookup {
	return func(email string) (time.Time, bool, error) {
		return p.googleAccountCreationTime(adminEmail, email)
	}
}

// googleAccountCreationTimes lists every account in the Google Workspace
// customer once, keyed by lower-case primary email and aliases. It is cheaper
// than per-user lookups when many members depend on the creation time.
func (p *Plugin) googleAccountCreationTimes(adminEmail string) (googleCreationTimeLookup, error) {
	type directoryUser struct {
		PrimaryEmail       string   `json:"primaryEmail"`
		Aliases            []string `json:"aliases"`
		NonEditableAliases []string `json:"nonEditableAliases"`
		CreationTime       string   `json:"creationTime"`
	}
	created := map[string]time.Time{}
	pageToken := ""
	for {
		query := url.Values{
			"customer": {"my_customer"}, "projection": {"basic"}, "viewType": {"admin_view"}, "maxResults": {"500"},
			"fields": {"nextPageToken,users(primaryEmail,aliases,nonEditableAliases,creationTime)"},
		}
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		var page struct {
			Users         []directoryUser `json:"users"`
			NextPageToken string          `json:"nextPageToken"`
		}
		if err := p.googleRequest(googleGroupsSyncServiceAccountKey, adminEmail, http.MethodGet, googleDirectoryURL+"/users?"+query.Encode(), nil, &page); err != nil {
			return nil, err
		}
		for _, user := range page.Users {
			at, err := time.Parse(time.RFC3339, user.CreationTime)
			if err != nil {
				return nil, fmt.Errorf("Google returned an invalid account creation time")
			}
			for _, email := range append(append([]string{user.PrimaryEmail}, user.Aliases...), user.NonEditableAliases...) {
				if email != "" {
					created[strings.ToLower(email)] = at
				}
			}
		}
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}
	return func(email string) (time.Time, bool, error) {
		at, ok := created[strings.ToLower(email)]
		return at, ok, nil
	}, nil
}

type teamRemovalDecision int

const (
	teamRemovalApply teamRemovalDecision = iota
	teamRemovalKeep
	teamRemovalUnknown
)

// decideTeamRemoval checks a user against the rules, looking up the Google
// account creation time when required. Users whose Google account cannot be
// found are kept and reported as unknown.
func (p *Plugin) decideTeamRemoval(rules scheduledmembership.Rules, user *model.User, lookup googleCreationTimeLookup) (teamRemovalDecision, error) {
	email, _ := p.googleOrganizationEmail(user.Email)
	switch rules.Decide(user.Id, email, time.UnixMilli(user.CreateAt)) {
	case scheduledmembership.Keep:
		return teamRemovalKeep, nil
	case scheduledmembership.Apply:
		return teamRemovalApply, nil
	}
	if email == "" {
		return teamRemovalUnknown, nil
	}
	created, found, err := lookup(email)
	if err != nil {
		return teamRemovalKeep, fmt.Errorf("read Google account creation time: %w", err)
	}
	if !found {
		return teamRemovalUnknown, nil
	}
	if rules.DecideGoogle(created) == scheduledmembership.Keep {
		return teamRemovalKeep, nil
	}
	return teamRemovalApply, nil
}

func teamRemovalSelectsGoogleGroup(selector string) bool {
	return selector != scheduledmembership.SelectorAll && selector != scheduledmembership.SelectorUsers
}

// teamRemovalCandidates lists active, non-bot team members matching the
// selector, excluding the creator.
func (p *Plugin) teamRemovalCandidates(job scheduledmembership.Job, adminEmail string) ([]*model.User, error) {
	if job.Selector == scheduledmembership.SelectorUsers {
		return p.teamRemovalTargetCandidates(job)
	}
	var selected map[string]bool
	if teamRemovalSelectsGoogleGroup(job.Selector) {
		emails, err := p.googleGroupUserEmails(job.Selector, adminEmail)
		if err != nil {
			return nil, fmt.Errorf("read Google Group %q: %w", job.Selector, err)
		}
		selected = emails
	}
	var users []*model.User
	const perPage = 200
	for page := 0; ; page++ {
		batch, appErr := p.API.GetUsersInTeam(job.TargetID, page, perPage)
		if appErr != nil {
			return nil, fmt.Errorf("list team members: %w", appErr)
		}
		for _, user := range batch {
			if user == nil || user.IsBot || user.DeleteAt != 0 || user.Id == job.CreatedBy {
				continue
			}
			if selected != nil {
				email, ok := p.googleOrganizationEmail(user.Email)
				if !ok || !selected[strings.ToLower(email)] {
					continue
				}
			}
			users = append(users, user)
		}
		if len(batch) < perPage {
			break
		}
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Username < users[j].Username })
	return users, nil
}

// teamRemovalTargetCandidates lists the job's listed users that can be
// removed now. Listed users that were deleted or left the team are skipped.
func (p *Plugin) teamRemovalTargetCandidates(job scheduledmembership.Job) ([]*model.User, error) {
	var users []*model.User
	for _, target := range job.Targets {
		user, appErr := p.API.GetUser(target.Value)
		if appErr != nil && appErr.StatusCode != http.StatusNotFound {
			return nil, fmt.Errorf("load listed user: %w", appErr)
		}
		if user == nil || user.IsBot || user.DeleteAt != 0 || user.Id == job.CreatedBy {
			continue
		}
		member, err := p.teamRemovalMember(job.TargetID, user.Id)
		if err != nil {
			return nil, err
		}
		if member {
			users = append(users, user)
		}
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Username < users[j].Username })
	return users, nil
}

// teamRemovalMember reports whether a user is an active team member; users
// who left the team are not an error.
func (p *Plugin) teamRemovalMember(teamID, userID string) (bool, error) {
	member, appErr := p.API.GetTeamMember(teamID, userID)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		return false, fmt.Errorf("check team membership: %w", appErr)
	}
	return member != nil && member.DeleteAt == 0, nil
}

// resolveTeamRemovalTargets resolves listed usernames to user IDs. Only
// unknown usernames are rejected; other users are skipped when the removal runs.
func (p *Plugin) resolveTeamRemovalTargets(names []string) ([]scheduledmembership.Item, error) {
	targets := make([]scheduledmembership.Item, 0, len(names))
	for _, name := range names {
		user, appErr := p.API.GetUserByUsername(name)
		if appErr != nil && appErr.StatusCode != http.StatusNotFound {
			return nil, fmt.Errorf("could not look up Mattermost user @%s; retry the command", name)
		}
		if user == nil {
			return nil, fmt.Errorf("could not find Mattermost user @%s", name)
		}
		targets = append(targets, scheduledmembership.Item{Kind: scheduledmembership.KindUser, Value: user.Id, Label: "@" + user.Username})
	}
	return scheduledmembership.AppendUnique(nil, targets...), nil
}

// resolveTeamRemovalItems resolves usernames to IDs and checks groups.
func (p *Plugin) resolveTeamRemovalItems(items []scheduledmembership.Item, adminEmail string) ([]scheduledmembership.Item, error) {
	resolved := make([]scheduledmembership.Item, 0, len(items))
	for _, item := range items {
		switch item.Kind {
		case scheduledmembership.KindUser:
			user, appErr := p.API.GetUserByUsername(strings.ToLower(item.Value))
			if appErr != nil || user == nil || user.DeleteAt != 0 {
				return nil, fmt.Errorf("could not find an active Mattermost user @%s", item.Value)
			}
			item = scheduledmembership.Item{Kind: item.Kind, Value: user.Id, Label: "@" + user.Username}
		case scheduledmembership.KindGroup:
			groupEmail, err := p.normalizeGoogleGroupEmail(item.Value)
			if err != nil {
				return nil, err
			}
			if _, err := p.googleGroupUserEmails(groupEmail, adminEmail); err != nil && !(item.AllowMissing && googleGroupMissing(err)) {
				return nil, fmt.Errorf("could not read Google Group %q: %s", groupEmail, googleUserFacingError(err))
			}
			item.Value = groupEmail
		}
		resolved = append(resolved, item)
	}
	return resolved, nil
}

// resolveTeamRemovalContact resolves @user or @usergroup.
func (p *Plugin) resolveTeamRemovalContact(contact string) (userID, groupID, label string, err error) {
	name := strings.ToLower(strings.TrimPrefix(contact, "@"))
	if user, appErr := p.API.GetUserByUsername(name); appErr == nil && user != nil {
		if user.DeleteAt != 0 || user.IsBot {
			return "", "", "", fmt.Errorf("the contact @%s must be an active user", name)
		}
		return user.Id, "", "@" + user.Username, nil
	}
	group, appErr := p.API.GetGroupByName(name)
	if appErr != nil || group == nil || group.DeleteAt != 0 {
		return "", "", "", fmt.Errorf("could not find a Mattermost user or usergroup @%s", name)
	}
	if !group.AllowReference {
		return "", "", "", fmt.Errorf("the usergroup @%s cannot be mentioned", name)
	}
	return "", group.Id, "@" + name, nil
}

// teamRemovalContactMention renders the current contact name, falling back to
// the creator if the contact is no longer available.
func (p *Plugin) teamRemovalContactMention(job scheduledmembership.Job) (string, error) {
	if job.ContactUserID != "" {
		if user, appErr := p.API.GetUser(job.ContactUserID); appErr == nil && user != nil && user.DeleteAt == 0 {
			return "@" + user.Username, nil
		}
	}
	if job.ContactGroupID != "" {
		if group, appErr := p.API.GetGroup(job.ContactGroupID); appErr == nil && group != nil && group.DeleteAt == 0 &&
			group.Name != nil && *group.Name != "" {
			return "@" + *group.Name, nil
		}
	}
	creator, appErr := p.API.GetUser(job.CreatedBy)
	if appErr != nil || creator == nil || creator.Username == "" {
		return "", fmt.Errorf("load scheduled removal creator: unavailable")
	}
	return "@" + creator.Username, nil
}

func teamRemovalSelectorLabel(job scheduledmembership.Job) string {
	switch job.Selector {
	case scheduledmembership.SelectorAll:
		return "everyone (`@all`)"
	case scheduledmembership.SelectorUsers:
		return fmt.Sprintf("%d listed users (%s)", len(job.Targets), teamRemovalTargetLabels(job.Targets))
	}
	return "members of Google Group `" + strings.ReplaceAll(job.Selector, "`", "'") + "`"
}

// teamRemovalTargetLabels quotes usernames so that posts do not mention them.
func teamRemovalTargetLabels(targets []scheduledmembership.Item) string {
	labels := make([]string, 0, len(targets))
	for _, target := range targets {
		label := target.Label
		if label == "" {
			label = target.Value
		}
		labels = append(labels, "`"+strings.ReplaceAll(label, "`", "'")+"`")
	}
	return teamRemovalPreviewList(labels)
}

func teamRemovalExemptionLabels(items []scheduledmembership.Item) string {
	if len(items) == 0 {
		return "none"
	}
	labels := make([]string, 0, len(items))
	for _, item := range items {
		label := "`" + strings.ReplaceAll(item.String(), "`", "'") + "`"
		if item.AllowMissing {
			label += " (may not exist yet)"
		}
		labels = append(labels, label)
	}
	return strings.Join(labels, ", ")
}

func teamRemovalTimeLabel(at time.Time, location *time.Location) string {
	return at.In(location).Format("2006-01-02 15:04") + " Stockholm time"
}
