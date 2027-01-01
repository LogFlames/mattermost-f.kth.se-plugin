package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/google-groups/server/scheduledmembership"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

const (
	teamRemovalAdminFlag      = "--admin"
	teamRemovalSystemAdminTip = "System admins: `/google group team remove --admin` for scheduled removal options."
)

// isTeamRemovalAdminCommand reports whether a team remove command uses the
// system-admin-only selector, options, or management flag.
func isTeamRemovalAdminCommand(fields []string) bool {
	if len(fields) < 5 || fields[3] != "remove" {
		return false
	}
	return strings.HasPrefix(fields[4], "@") || isTeamRemovalAdminFlag(fields[4]) ||
		(len(fields) > 5 && strings.HasPrefix(fields[5], "{"))
}

// isTeamRemovalAdminFlag also accepts the em dash that clients often substitute for "--".
func isTeamRemovalAdminFlag(value string) bool {
	return value == teamRemovalAdminFlag || value == "—admin"
}

func (p *Plugin) isSystemAdmin(userID string) bool {
	return p.API.HasPermissionTo(userID, model.PermissionManageSystem)
}

func (p *Plugin) withTeamRemovalAdminTip(userID, usage string) string {
	if p.isSystemAdmin(userID) {
		return usage + "\n" + teamRemovalSystemAdminTip
	}
	return usage
}

func teamRemovalAdminUsage() string {
	return strings.Join([]string{
		"Usage: `/google group team remove GROUP_EMAIL|@all|@USERNAME,@USERNAME... {options}` (system admins only)",
		"Removes members of this team, now or on a scheduled date. `@all` selects every team member; a comma-separated list of `@USERNAME`s selects those users (unknown usernames are rejected; listed users who are not team members are skipped). You, bots, and deactivated accounts are never removed.",
		"",
		"Options (comma-separated inside braces, all optional):",
		"- `except:[ITEM,...]` keeps matching users. Items: `g:GROUP` (Google Group members, including nested groups), `u:USERNAME`, `mm_createat_after:YYYY-MM-DD` (Mattermost accounts created on or after the date), `g_creationtime_after:YYYY-MM-DD` (Google accounts created on or after the date).",
		"- `allow_missing:[GROUP,...]` lets the listed `g:` exemption groups not exist yet. If one is still missing when warnings are due, they are postponed once to the next day at the configured removal time (even if the group is created sooner) and the whole removal fails if it is still missing then. Other groups must exist when you run the command.",
		"- `at:YYYY-MM-DD` removes at the configured time (Stockholm time) on that date instead of now.",
		"- `dm:true` sends a direct message one week before removal (immediately if sooner) and another after removal.",
		"- `contact:@USERNAME` or `contact:@USER_GROUP` is who the messages direct users to. Requires `dm:true`; defaults to you.",
		"",
		"Who is removed is re-evaluated when the removal runs.",
		"",
		"Scheduled removals:",
		"- `/google group team remove --admin list`",
		"- `/google group team remove --admin cancel ID`",
		"- `/google group team remove --admin exclude ID ITEM [ITEM...]` adds exemptions.",
		"- `/google group team remove --admin include ID @USERNAME,@USERNAME...` adds users to a removal of listed users before its warnings or removal start.",
		"",
		"Example: `/google group team remove @all {except:[g:year-27,u:username,mm_createat_after:2026-08-01],at:2027-10-01,dm:true,contact:@helpdesk}`",
		"Example: `/google group team remove @user1,@user2 {at:2027-01-01,dm:true}`",
	}, "\n")
}

func (p *Plugin) teamRemovalAdminCommand(args *model.CommandArgs, fields []string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	if !isTeamRemovalAdminFlag(fields[4]) {
		return p.teamRemovalCreateCommand(args, fields)
	}
	if len(fields) == 5 {
		response.Text = teamRemovalAdminUsage()
		return response, nil
	}
	switch fields[5] {
	case "list":
		if len(fields) != 6 {
			response.Text = "Usage: `/google group team remove --admin list`"
			return response, nil
		}
		response.Text = p.teamRemovalList(args.TeamId)
		return response, nil
	case "cancel":
		if len(fields) != 7 {
			response.Text = "Usage: `/google group team remove --admin cancel ID`"
			return response, nil
		}
		return p.teamRemovalCancelCommand(args, fields[6])
	case "exclude":
		if len(fields) < 8 {
			response.Text = "Usage: `/google group team remove --admin exclude ID ITEM [ITEM...]`"
			return response, nil
		}
		response.Text = p.teamRemovalExcludeCommand(args, fields[6], strings.Join(fields[7:], " "))
		return response, nil
	case "include":
		if len(fields) < 8 {
			response.Text = "Usage: `/google group team remove --admin include ID @USERNAME,@USERNAME...`"
			return response, nil
		}
		return p.teamRemovalIncludeCommand(args, fields[6], strings.Join(fields[7:], " "))
	default:
		response.Text = teamRemovalAdminUsage()
		return response, nil
	}
}

// teamRemovalPreviewLimit caps each username list in the confirmation modal.
const teamRemovalPreviewLimit = 100

type teamRemovalEstimate struct {
	Remove  []string
	Exempt  []string
	Unknown []string
	// RemoveUsers are the accounts listed in Remove.
	RemoveUsers []*model.User
	// Skipped lists selected users that are not removable team members.
	Skipped []string
	// MissingGroups are allowed exempt groups that do not exist yet.
	MissingGroups []string
}

func (p *Plugin) teamRemovalCreateCommand(args *model.CommandArgs, fields []string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	location, err := time.LoadLocation(scheduledmembership.TimeZone)
	if err != nil {
		return nil, model.NewAppError("teamRemovalCreateCommand", "plugin.google_groups.team_removal", nil, err.Error(), http.StatusInternalServerError)
	}
	listsUsers := strings.HasPrefix(fields[4], "@") && fields[4] != scheduledmembership.SelectorAll
	selectorEnd := 5
	if listsUsers {
		for selectorEnd < len(fields) && !strings.HasPrefix(fields[selectorEnd], "{") {
			selectorEnd++
		}
	}
	var options scheduledmembership.Options
	if len(fields) > selectorEnd {
		options, err = scheduledmembership.ParseOptions(strings.Join(fields[selectorEnd:], " "))
		if err != nil {
			response.Text = err.Error() + "\n\n" + teamRemovalAdminUsage()
			return response, nil
		}
	}
	selectorText := fields[4]
	if listsUsers {
		selectorText = strings.Join(fields[4:selectorEnd], " ")
	}
	selector, usernames, err := p.parseTeamRemovalSelector(selectorText)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if message := p.teamRemovalAccessMessage(args.UserId, args.TeamId, options); message != "" {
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
	team, appErr := p.API.GetTeam(args.TeamId)
	if appErr != nil {
		return nil, appErr
	}
	prepared, err := p.prepareTeamRemoval(args.UserId, team, channel.Id, selector, usernames, options, location)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	job, removeAt, estimate := prepared.Job, prepared.RemoveAt, prepared.Estimate
	actingEmail, err := p.googleGroupActingEmail(args.UserId)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	plan := googleGroupConfirmation{
		Action: "team_scheduled_remove", UserID: args.UserId, TeamID: args.TeamId, ChannelID: channel.Id,
		GroupEmail: selector, ActingEmail: actingEmail, MemberCount: len(estimate.Remove), ScheduledJob: &job,
	}
	return p.openGoogleGroupConfirmationText(args, plan, teamRemovalIntroduction(job, team, removeAt, location, estimate))
}

// parseTeamRemovalSelector parses `@all`, `@user1,@user2`, or a group e-mail
// address or name.
func (p *Plugin) parseTeamRemovalSelector(text string) (string, []string, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == scheduledmembership.SelectorAll:
		return scheduledmembership.SelectorAll, nil, nil
	case strings.HasPrefix(text, "@"):
		usernames, err := scheduledmembership.ParseUsernames(text)
		return scheduledmembership.SelectorUsers, usernames, err
	}
	selector, err := p.normalizeGoogleGroupEmail(text)
	return selector, nil, err
}

// teamRemovalAccessMessage returns a user-facing reason why the user cannot
// create the removal, or an empty string.
func (p *Plugin) teamRemovalAccessMessage(userID, teamID string, options scheduledmembership.Options) string {
	if config := p.getConfiguration(); options.Date != "" && config.teamRemovalSettingsError != nil {
		return "Scheduled team removal settings are invalid; fix them in the plugin settings: " + config.teamRemovalSettingsError.Error()
	}
	return p.googleGroupTeamPermissionMessage(userID, teamID, model.PermissionRemoveUserFromTeam, "remove")
}

type preparedTeamRemoval struct {
	Job      scheduledmembership.Job
	RemoveAt time.Time
	Estimate teamRemovalEstimate
}

// prepareTeamRemoval resolves a new removal job and estimates its effect.
// Returned errors are user-facing.
func (p *Plugin) prepareTeamRemoval(userID string, team *model.Team, channelID, selector string, usernames []string, options scheduledmembership.Options, location *time.Location) (preparedTeamRemoval, error) {
	var prepared preparedTeamRemoval
	job := scheduledmembership.Job{
		ID: model.NewId(), Action: scheduledmembership.ActionRemove, TargetType: scheduledmembership.TargetTeam, TargetID: team.Id,
		ChannelID: channelID, CreatedBy: userID, CreatedAt: time.Now().UnixMilli(), Selector: selector,
		Date: options.Date, DM: options.DM, State: scheduledmembership.StatePending,
	}
	removeAt, err := p.teamRemovalTime(job, location)
	if err != nil {
		return prepared, err
	}
	if options.Date != "" && !removeAt.After(time.Now()) {
		return prepared, fmt.Errorf("The removal time %s has already passed; choose a later date.", teamRemovalTimeLabel(removeAt, location))
	}
	adminEmail := ""
	if teamRemovalNeedsGoogle(selector, options.Except) {
		if adminEmail, err = p.teamRemovalAdminEmail(); err != nil {
			return prepared, err
		}
	}
	if job.Exemptions, err = p.resolveTeamRemovalItems(options.Except, adminEmail); err != nil {
		return prepared, err
	}
	if selector == scheduledmembership.SelectorUsers {
		if job.Targets, err = p.resolveTeamRemovalTargets(usernames); err != nil {
			return prepared, err
		}
	}
	if options.Contact != "" {
		if job.ContactUserID, job.ContactGroupID, job.ContactLabel, err = p.resolveTeamRemovalContact(options.Contact); err != nil {
			return prepared, err
		}
	}
	estimate, err := p.teamRemovalEstimate(job, location, adminEmail)
	if err != nil {
		return prepared, fmt.Errorf("Could not estimate who would be removed: %s", googleUserFacingError(err))
	}
	return preparedTeamRemoval{Job: job, RemoveAt: removeAt, Estimate: estimate}, nil
}

// teamRemovalEstimate applies the same decisions as the worker would if the
// removal ran now, including Google account creation times.
func (p *Plugin) teamRemovalEstimate(job scheduledmembership.Job, location *time.Location, adminEmail string) (teamRemovalEstimate, error) {
	var estimate teamRemovalEstimate
	rules, missing, err := p.teamRemovalRules(job, location, adminEmail, true)
	if err != nil {
		return estimate, err
	}
	estimate.MissingGroups = missing
	candidates, err := p.teamRemovalCandidates(job, adminEmail)
	if err != nil {
		return estimate, err
	}
	var lookup googleCreationTimeLookup
	lazyLookup := func(email string) (time.Time, bool, error) {
		if lookup == nil {
			if lookup, err = p.googleAccountCreationTimes(adminEmail); err != nil {
				return time.Time{}, false, err
			}
		}
		return lookup(email)
	}
	for _, user := range candidates {
		decision, err := p.decideTeamRemoval(rules, user, lazyLookup)
		if err != nil {
			return estimate, err
		}
		name := "@" + user.Username
		switch decision {
		case teamRemovalApply:
			estimate.Remove = append(estimate.Remove, name)
			estimate.RemoveUsers = append(estimate.RemoveUsers, user)
		case teamRemovalKeep:
			estimate.Exempt = append(estimate.Exempt, name)
		case teamRemovalUnknown:
			estimate.Unknown = append(estimate.Unknown, name)
		}
	}
	if job.Selector == scheduledmembership.SelectorUsers {
		removable := make(map[string]bool, len(candidates))
		for _, user := range candidates {
			removable[user.Id] = true
		}
		for _, target := range job.Targets {
			if !removable[target.Value] {
				estimate.Skipped = append(estimate.Skipped, target.Label)
			}
		}
	}
	return estimate, nil
}

func teamRemovalPreviewList(names []string) string {
	if len(names) <= teamRemovalPreviewLimit {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(names[:teamRemovalPreviewLimit], ", "), len(names)-teamRemovalPreviewLimit)
}

func teamRemovalIntroduction(job scheduledmembership.Job, team *model.Team, removeAt time.Time, location *time.Location, estimate teamRemovalEstimate) string {
	teamName := job.TargetID
	if team != nil {
		teamName = team.DisplayName
	}
	when, dm := teamRemovalScheduleLabels(job, removeAt, location)
	lines := []string{
		fmt.Sprintf("Remove members from team **%s**?", strings.ReplaceAll(teamName, "*", "")),
		"- Selection: " + teamRemovalSelectorLabel(job),
		"- Exemptions: " + teamRemovalExemptionLabels(job.Exemptions),
		"- Always kept: you, the contact user, bots, and deactivated accounts",
		"- Removal: " + when,
		"- Direct messages: " + dm,
	}
	return strings.Join(append(lines, teamRemovalEstimateLines(estimate)...), "\n")
}

// teamRemovalScheduleLabels describes when the removal runs and which direct
// messages it sends.
func teamRemovalScheduleLabels(job scheduledmembership.Job, removeAt time.Time, location *time.Location) (string, string) {
	when := "immediately after confirmation"
	if job.Date != "" {
		when = teamRemovalTimeLabel(removeAt, location)
	}
	dm := "no"
	if job.DM {
		contact := job.ContactLabel
		if contact == "" {
			contact = "you"
		}
		dm = "after removal; contact " + contact
		if job.Date != "" {
			dm = fmt.Sprintf("warning at %s (immediately if already passed) and after removal; contact %s",
				teamRemovalTimeLabel(scheduledmembership.NoticeTime(removeAt, location), location), contact)
		}
	}
	return when, dm
}

func teamRemovalEstimateLines(estimate teamRemovalEstimate) []string {
	lines := []string{"", fmt.Sprintf("If run now, **%d** selected members would be removed:", len(estimate.Remove))}
	if len(estimate.Remove) > 0 {
		lines = append(lines, teamRemovalPreviewList(estimate.Remove))
	}
	if len(estimate.Exempt) > 0 {
		lines = append(lines, "", fmt.Sprintf("**%d** selected members are kept by exemptions or as the contact:", len(estimate.Exempt)), teamRemovalPreviewList(estimate.Exempt))
	}
	if len(estimate.Unknown) > 0 {
		lines = append(lines, "", fmt.Sprintf("**%d** selected members are kept because their Google account creation time could not be found:", len(estimate.Unknown)), teamRemovalPreviewList(estimate.Unknown))
	}
	if len(estimate.Skipped) > 0 {
		lines = append(lines, "", fmt.Sprintf("**%d** listed users are skipped because they are not team members, are bots or deactivated, or are you:", len(estimate.Skipped)), teamRemovalPreviewList(estimate.Skipped))
	}
	if len(estimate.MissingGroups) > 0 {
		lines = append(lines, "", "These exempt Google Groups do not exist yet and protect nobody in this estimate: "+teamRemovalPreviewList(estimate.MissingGroups)+". The removal waits until they exist and expires if they do not exist by the removal time.")
	}
	return append(lines, "", "Membership and exemptions are re-evaluated when the removal runs.")
}

func (p *Plugin) teamRemovalList(teamID string) string {
	jobs, err := p.scheduledMembershipJobs()
	if err != nil {
		p.reportError("List scheduled team removals failed", "error", err)
		return "Could not list scheduled removals. Check the server logs."
	}
	location, err := time.LoadLocation(scheduledmembership.TimeZone)
	if err != nil {
		return "Could not load the Stockholm time zone."
	}
	var lines []string
	for _, job := range jobs {
		if job.TargetType != scheduledmembership.TargetTeam || job.TargetID != teamID {
			continue
		}
		when := "now"
		if at, err := p.teamRemovalTime(job, location); err == nil && job.Date != "" {
			when = teamRemovalTimeLabel(at, location)
		} else if err != nil {
			when = job.Date + " (invalid removal time setting)"
		}
		creator := "`" + job.CreatedBy + "`"
		if user, appErr := p.API.GetUser(job.CreatedBy); appErr == nil && user != nil {
			creator = "@" + user.Username
		}
		dm := "no DMs"
		if job.DM {
			dm = "DMs"
			if job.ContactLabel != "" {
				dm += ", contact " + job.ContactLabel
			}
		}
		lines = append(lines, fmt.Sprintf("- `%s`: %s at %s, %s, state %s, created by %s. Exemptions: %s",
			job.ID, teamRemovalSelectorLabel(job), when, dm, job.State, creator, teamRemovalExemptionLabels(job.Exemptions)))
	}
	if len(lines) == 0 {
		return "No scheduled removals for this team."
	}
	return "#### Scheduled removals for this team\n\n" + strings.Join(lines, "\n")
}

func (p *Plugin) teamRemovalCancelCommand(args *model.CommandArgs, id string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	job, err := p.loadScheduledMembershipJob(id)
	if errors.Is(err, errScheduledMembershipJobNotFound) {
		response.Text = fmt.Sprintf("Scheduled removal `%s` was not found.", strings.ReplaceAll(id, "`", "'"))
		return response, nil
	}
	if err != nil {
		p.reportError("Load scheduled team removal failed", "job_id", id, "error", err)
		response.Text = "Could not load the scheduled removal. Check the server logs."
		return response, nil
	}
	if args.TeamId == "" || args.ChannelId == "" {
		response.Text = "Run this command in a team channel."
		return response, nil
	}
	teamName := job.TargetID
	if team, appErr := p.API.GetTeam(job.TargetID); appErr == nil && team != nil {
		teamName = team.DisplayName
	}
	actingEmail, err := p.googleGroupActingEmail(args.UserId)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	plan := googleGroupConfirmation{
		Action: "team_removal_cancel", UserID: args.UserId, TeamID: args.TeamId, ChannelID: args.ChannelId,
		GroupEmail: job.Selector, ActingEmail: actingEmail, ScheduledJobID: job.ID,
	}
	introduction := fmt.Sprintf("Cancel scheduled removal `%s` of %s from team **%s**? Users already removed stay removed.",
		job.ID, teamRemovalSelectorLabel(job), strings.ReplaceAll(teamName, "*", ""))
	return p.openGoogleGroupConfirmationText(args, plan, introduction)
}

func (p *Plugin) teamRemovalExcludeCommand(args *model.CommandArgs, id, input string) string {
	items, err := scheduledmembership.ParseItems(scheduledmembership.SplitItems(input))
	if err != nil {
		return err.Error()
	}
	job, err := p.loadScheduledMembershipJob(id)
	if errors.Is(err, errScheduledMembershipJobNotFound) {
		return fmt.Sprintf("Scheduled removal `%s` was not found.", strings.ReplaceAll(id, "`", "'"))
	}
	if err != nil {
		p.reportError("Load scheduled team removal failed", "job_id", id, "error", err)
		return "Could not load the scheduled removal. Check the server logs."
	}
	adminEmail := ""
	if teamRemovalNeedsGoogle(scheduledmembership.SelectorAll, items) {
		if adminEmail, err = p.teamRemovalAdminEmail(); err != nil {
			return err.Error()
		}
	}
	resolved, err := p.resolveTeamRemovalItems(items, adminEmail)
	if err != nil {
		return err.Error()
	}
	lock, err := cluster.NewMutex(p.API, "google_groups_sync")
	if err != nil {
		return "Could not lock Google Group operations; retry the command."
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := lock.LockWithContext(ctx); err != nil {
		return "Google Group operations are busy; retry the command."
	}
	defer lock.Unlock()
	job, err = p.loadScheduledMembershipJob(id)
	if errors.Is(err, errScheduledMembershipJobNotFound) {
		return fmt.Sprintf("Scheduled removal `%s` has finished or was cancelled.", id)
	}
	if err != nil {
		p.reportError("Load scheduled team removal failed", "job_id", id, "error", err)
		return "Could not load the scheduled removal. Check the server logs."
	}
	before := len(job.Exemptions)
	job.Exemptions = scheduledmembership.AppendUnique(job.Exemptions, resolved...)
	if len(job.Exemptions) == before {
		return "These exemptions are already part of the scheduled removal. Exemptions: " + teamRemovalExemptionLabels(job.Exemptions)
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		p.reportError("Save scheduled team removal exemptions failed", "job_id", id, "error", err)
		return "Could not save the exemptions. Check the server logs."
	}
	p.auditAt(auditSyncs, fmt.Sprintf("User `%s` added exemptions to scheduled team removal `%s` (team `%s`): %s.",
		args.UserId, job.ID, job.TargetID, teamRemovalExemptionLabels(job.Exemptions[before:])))
	note := ""
	if job.State == scheduledmembership.StateApplying {
		note = " Removal is in progress; the exemptions apply to users not yet processed."
	}
	return fmt.Sprintf("Updated scheduled removal `%s`. Exemptions: %s.%s", job.ID, teamRemovalExemptionLabels(job.Exemptions), note)
}

// teamRemovalIncludeBlocked explains why users cannot be added. Users are only
// added before a phase snapshots its candidates, so everyone added is warned.
func teamRemovalIncludeBlocked(job scheduledmembership.Job) string {
	if job.Selector != scheduledmembership.SelectorUsers {
		return "Only scheduled removals of listed users can include more users; schedule a separate removal instead."
	}
	if job.State != scheduledmembership.StatePending {
		return "Warnings or removal have already started for this scheduled removal; cancel it and schedule a new removal instead."
	}
	return ""
}

func (p *Plugin) teamRemovalIncludeCommand(args *model.CommandArgs, id, input string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	names, err := scheduledmembership.ParseUsernames(input)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	job, err := p.loadScheduledMembershipJob(id)
	if errors.Is(err, errScheduledMembershipJobNotFound) {
		response.Text = fmt.Sprintf("Scheduled removal `%s` was not found.", strings.ReplaceAll(id, "`", "'"))
		return response, nil
	}
	if err != nil {
		p.reportError("Load scheduled team removal failed", "job_id", id, "error", err)
		response.Text = "Could not load the scheduled removal. Check the server logs."
		return response, nil
	}
	if message := teamRemovalIncludeBlocked(job); message != "" {
		response.Text = message
		return response, nil
	}
	if args.TeamId == "" || args.ChannelId == "" {
		response.Text = "Run this command in a team channel."
		return response, nil
	}
	targets, err := p.resolveTeamRemovalTargets(names)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	listed := make(map[string]bool, len(job.Targets))
	for _, target := range job.Targets {
		listed[target.Value] = true
	}
	var added []scheduledmembership.Item
	for _, target := range targets {
		if !listed[target.Value] {
			added = append(added, target)
		}
	}
	if len(added) == 0 {
		response.Text = "These users are already part of the scheduled removal. Selection: " + teamRemovalSelectorLabel(job)
		return response, nil
	}
	location, err := time.LoadLocation(scheduledmembership.TimeZone)
	if err != nil {
		return nil, model.NewAppError("teamRemovalIncludeCommand", "plugin.google_groups.team_removal", nil, err.Error(), http.StatusInternalServerError)
	}
	adminEmail := ""
	if teamRemovalNeedsGoogle(job.Selector, job.Exemptions) {
		if adminEmail, err = p.teamRemovalAdminEmail(); err != nil {
			response.Text = err.Error()
			return response, nil
		}
	}
	preview := job
	preview.Targets = added
	estimate, err := p.teamRemovalEstimate(preview, location, adminEmail)
	if err != nil {
		response.Text = fmt.Sprintf("Could not estimate who would be removed: %s", googleUserFacingError(err))
		return response, nil
	}
	actingEmail, err := p.googleGroupActingEmail(args.UserId)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	teamName := job.TargetID
	if team, appErr := p.API.GetTeam(job.TargetID); appErr == nil && team != nil {
		teamName = team.DisplayName
	}
	when := "immediately"
	if at, err := p.teamRemovalTime(job, location); err != nil {
		when = job.Date + " (invalid removal time setting)"
	} else if job.Date != "" {
		when = teamRemovalTimeLabel(at, location)
	}
	plan := googleGroupConfirmation{
		Action: "team_removal_include", UserID: args.UserId, TeamID: args.TeamId, ChannelID: args.ChannelId,
		GroupEmail: job.Selector, ActingEmail: actingEmail, MemberCount: len(estimate.Remove),
		ScheduledJobID: job.ID, ScheduledTargets: added,
	}
	lines := []string{
		fmt.Sprintf("Add users to scheduled removal `%s` from team **%s**?", job.ID, strings.ReplaceAll(teamName, "*", "")),
		"- Added users: " + teamRemovalTargetLabels(added),
		"- Exemptions: " + teamRemovalExemptionLabels(job.Exemptions),
		"- Removal: " + when,
	}
	lines = append(lines, teamRemovalEstimateLines(estimate)...)
	return p.openGoogleGroupConfirmationText(args, plan, strings.Join(lines, "\n"))
}

func (p *Plugin) applyTeamRemovalInclude(plan googleGroupConfirmation) (string, error) {
	job, err := p.loadScheduledMembershipJob(plan.ScheduledJobID)
	if errors.Is(err, errScheduledMembershipJobNotFound) {
		return "", fmt.Errorf("the scheduled removal has already finished or was cancelled")
	}
	if err != nil {
		return "", err
	}
	if message := teamRemovalIncludeBlocked(job); message != "" {
		return "", errors.New(message)
	}
	for _, target := range plan.ScheduledTargets {
		if target.Kind != scheduledmembership.KindUser || target.Value == "" {
			return "", fmt.Errorf("invalid user in scheduled removal")
		}
	}
	before := len(job.Targets)
	job.Targets = scheduledmembership.AppendUnique(job.Targets, plan.ScheduledTargets...)
	if len(job.Targets) == before {
		return "These users are already part of the scheduled removal. Selection: " + teamRemovalSelectorLabel(job), nil
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		return "", err
	}
	p.wakeTeamRemovalWorker()
	return fmt.Sprintf("Updated scheduled removal `%s`. Selection: %s.", job.ID, teamRemovalSelectorLabel(job)), nil
}

// applyTeamRemovalConfirmation runs under the Google Groups operation lock.
func (p *Plugin) applyTeamRemovalConfirmation(plan googleGroupConfirmation) (string, error) {
	if !p.isSystemAdmin(plan.UserID) {
		return "", fmt.Errorf("only system admins can manage scheduled team removals")
	}
	if plan.Action == "team_removal_include" {
		return p.applyTeamRemovalInclude(plan)
	}
	if plan.Action == "team_removal_cancel" {
		job, err := p.loadScheduledMembershipJob(plan.ScheduledJobID)
		if errors.Is(err, errScheduledMembershipJobNotFound) {
			return "", fmt.Errorf("the scheduled removal has already finished or was cancelled")
		}
		if err != nil {
			return "", err
		}
		if err := p.deleteScheduledMembershipJob(job.ID); err != nil {
			return "", err
		}
		return fmt.Sprintf("Cancelled scheduled removal `%s`. Users already removed stay removed.", job.ID), nil
	}
	if plan.ScheduledJob == nil {
		return "", fmt.Errorf("invalid scheduled removal")
	}
	job := *plan.ScheduledJob
	if !model.IsValidId(job.ID) || job.TargetID != plan.TeamID || job.CreatedBy != plan.UserID ||
		(job.Selector == scheduledmembership.SelectorUsers) != (len(job.Targets) > 0) {
		return "", fmt.Errorf("invalid scheduled removal")
	}
	if message := p.googleGroupTeamPermissionMessage(plan.UserID, plan.TeamID, model.PermissionRemoveUserFromTeam, "remove"); message != "" {
		return "", fmt.Errorf("%s", message)
	}
	channel, appErr := p.googleGroupSyncChannel(&model.CommandArgs{TeamId: plan.TeamID, ChannelId: plan.ChannelID})
	if appErr != nil {
		return "", fmt.Errorf("load channel: %s", appErr.Error())
	}
	if channel == nil {
		return "", fmt.Errorf("the channel is no longer active")
	}
	if err := p.requireGoogleSyncChannelMember(channel.Id, plan.UserID); err != nil {
		return "", err
	}
	team, appErr := p.API.GetTeam(plan.TeamID)
	if appErr != nil {
		return "", fmt.Errorf("load team: %s", appErr.Error())
	}
	if team == nil || team.DeleteAt != 0 {
		return "", fmt.Errorf("the team is no longer active")
	}
	return p.saveNewTeamRemoval(job, team)
}

// saveNewTeamRemoval stores a confirmed removal job and wakes the worker. An
// undated job is removed immediately by the worker.
func (p *Plugin) saveNewTeamRemoval(job scheduledmembership.Job, team *model.Team) (string, error) {
	location, err := time.LoadLocation(scheduledmembership.TimeZone)
	if err != nil {
		return "", err
	}
	job.CreatedAt = time.Now().UnixMilli()
	job.State = scheduledmembership.StatePending
	removeAt, err := p.teamRemovalTime(job, location)
	if err != nil {
		return "", err
	}
	if job.Date != "" && !removeAt.After(time.Now()) {
		return "", fmt.Errorf("the removal time has passed; run the command again with a later date")
	}
	if err := p.saveScheduledMembershipJob(job); err != nil {
		return "", err
	}
	p.wakeTeamRemovalWorker()
	when := "now"
	if job.Date != "" {
		when = "at " + teamRemovalTimeLabel(removeAt, location)
	}
	manage := "list|cancel|exclude"
	if job.Selector == scheduledmembership.SelectorUsers {
		manage += "|include"
	}
	return fmt.Sprintf("Scheduled removal `%s` of %s from team %s will run %s. Manage it with `/google group team remove --admin %s`.",
		job.ID, teamRemovalSelectorLabel(job), team.DisplayName, when, manage), nil
}
