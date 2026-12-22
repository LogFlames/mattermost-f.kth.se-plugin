package main

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/defaultchannels"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
)

// internationalOnboardingAction re-runs international onboarding for one user.
const internationalOnboardingAction = "international_onboarding"

// buildInternationalOnboardingPreview checks the user in Keycloak and lists the
// detectable changes a full onboarding re-run would make. It has no side effects.
func (p *Plugin) buildInternationalOnboardingPreview(requesterID string, input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	if !p.API.HasPermissionTo(requesterID, model.PermissionManageSystem) {
		return nil, dashboard.Error(http.StatusForbidden, "Only system admins can re-run international onboarding.")
	}
	reference := strings.TrimSpace(input.Username)
	if reference == "" || reference == "@" {
		return nil, dashboard.Error(http.StatusBadRequest, "Enter a Mattermost username.")
	}
	if !strings.HasPrefix(reference, "@") {
		reference = "@" + reference
	}
	user, err := p.migrationMattermostUser(reference)
	if err != nil {
		return nil, dashboard.Error(http.StatusBadRequest, "Could not find that Mattermost user. Check the username and try again.")
	}
	if err := validateInternationalOnboardingTarget(user); err != nil {
		return nil, dashboard.Error(http.StatusConflict, "Cannot re-run international onboarding: "+err.Error()+".")
	}
	international, err := p.isActuallyInternational(user.Email)
	if err != nil {
		reporting.Debug(p.API, "International onboarding preview could not check Keycloak", "user_id", user.Id, "error", err.Error())
		return nil, dashboard.Error(http.StatusBadGateway, "Could not check the user's international status in Keycloak. Nothing was changed.")
	}
	preview := &dashboard.Preview{Changes: []dashboard.Change{}, Warnings: []string{}}
	if !international {
		preview.Summary = "@" + user.Username + " is not an international student according to Keycloak. Nothing will change."
		return preview, nil
	}

	config := p.getConfiguration()
	change := func(kind, target, before, after string) {
		preview.Changes = append(preview.Changes, dashboard.Change{Kind: kind, UserID: user.Id, Username: user.Username, Channel: target, Before: before, After: after})
	}
	teams, err := p.internationalOnboardingTeams(config)
	if err != nil {
		return nil, dashboard.Error(http.StatusBadRequest, "A configured international team is unavailable. Review the System Console settings.")
	}
	joiningSwedishTeam := false
	for _, team := range teams {
		if _, appErr := p.API.GetTeamMember(team.Id, user.Id); appErr != nil {
			if appErr.StatusCode != http.StatusNotFound {
				return nil, dashboard.Error(http.StatusInternalServerError, "Could not check team membership.")
			}
			change("add_team", "Team: "+team.DisplayName, "Not a team member", "Team member")
			joiningSwedishTeam = joiningSwedishTeam || slices.Contains(config.InternationalStudents_DefaultSwedishTeams, team.Id)
		}
	}

	channelIDs := slices.Clone(config.InternationalStudents_DefaultChannels)
	slices.Sort(channelIDs)
	for _, id := range slices.Compact(channelIDs) {
		channel, appErr := p.API.GetChannel(id)
		if appErr != nil || channel == nil || channel.DeleteAt != 0 {
			return nil, dashboard.Error(http.StatusBadRequest, "An international default channel is unavailable. Review the System Console settings.")
		}
		if _, appErr := p.API.GetChannelMember(id, user.Id); appErr != nil {
			if appErr.StatusCode != http.StatusNotFound {
				return nil, dashboard.Error(http.StatusInternalServerError, "Could not check channel membership.")
			}
			change("add_channel", channel.DisplayName, "Not a member", "Member; category placement queued")
			continue
		}
		change("category", channel.DisplayName, "Member", "Category placement queued again")
	}

	if !slices.Contains(config.InternationalStudents_Users, user.Id) {
		change("track", "Tracked SAML users", "Not tracked", "Tracked")
	}

	if len(config.InternationalStudents_DefaultSwedishTeams) > 0 {
		mutes, pending, appErr := p.previewInternationalMutes(user.Id, config)
		if appErr != nil {
			return nil, appErr
		}
		for _, channel := range mutes {
			change("mute", channel.DisplayName, "Notifications on", "Muted")
		}
		for _, channel := range pending {
			change("mute_pending", channel.DisplayName, "Default channel membership pending", "Muted once joined; muting fails until then")
		}
	}
	// Always include the full re-run itself so a confirmed international user
	// can be re-onboarded even when no individual difference is detectable.
	change("rerun", "All onboarding steps", "International in Keycloak", "Teams, channels, tracking, category placement, and muting re-run")

	preview.Summary = "Re-run international onboarding for @" + user.Username + ": teams, channels, tracking, category placement, and muting."
	preview.Warnings = append(preview.Warnings, "Applying re-runs every onboarding step, not only the listed changes. Existing memberships are kept; nothing is removed.")
	if joiningSwedishTeam {
		preview.Warnings = append(preview.Warnings, "Default channels in newly joined Swedish teams are muted after the user is added to them. If muting is reported as failed, re-run onboarding again later.")
	}
	return preview, nil
}

// previewInternationalMutes lists default channels muteExistingDefaultChannels
// would mute now, and default channels it cannot mute until the user joins them.
func (p *Plugin) previewInternationalMutes(userID string, config *configuration) ([]*model.Channel, []*model.Channel, *model.AppError) {
	defaults, err := defaultchannels.GetDefaultChannels(p.API)
	if err != nil {
		reporting.Debug(p.API, "International onboarding preview could not load default channels", "user_id", userID, "error", err.Error())
		return nil, nil, dashboard.Error(http.StatusBadGateway, "Could not load default channels from the default channels plugin.")
	}
	mutes, pending := []*model.Channel{}, []*model.Channel{}
	for _, teamID := range config.InternationalStudents_DefaultSwedishTeams {
		member, appErr := p.API.GetTeamMember(teamID, userID)
		if appErr != nil && appErr.StatusCode != http.StatusNotFound {
			return nil, nil, dashboard.Error(http.StatusInternalServerError, "Could not check team membership.")
		}
		if appErr != nil || member == nil || member.DeleteAt != 0 {
			continue
		}
		for page := 0; ; page++ {
			channels, appErr := p.API.GetPublicChannelsForTeam(teamID, page, 100)
			if appErr != nil {
				return nil, nil, dashboard.Error(http.StatusInternalServerError, "Could not list team channels.")
			}
			for _, channel := range channels {
				if !p.isDefaultPublicInternationalStudentChannel(channel, config, defaults.ChannelIDs) {
					continue
				}
				channelMember, appErr := p.API.GetChannelMember(channel.Id, userID)
				if appErr != nil && appErr.StatusCode != http.StatusNotFound {
					return nil, nil, dashboard.Error(http.StatusInternalServerError, "Could not check channel membership.")
				}
				if appErr != nil {
					if channel.Name == model.DefaultChannelName || defaults.Enabled {
						pending = append(pending, channel)
					}
					continue
				}
				if channelMember != nil && !channelMember.IsChannelMuted() {
					mutes = append(mutes, channel)
				}
			}
			if len(channels) < 100 {
				break
			}
		}
	}
	return mutes, pending, nil
}

// applyInternationalOnboardingPreview re-runs every onboarding step for the
// reviewed user. The dashboard handler audits the returned result.
func (p *Plugin) applyInternationalOnboardingPreview(ctx context.Context, requesterID string, preview *dashboard.Preview) map[string]any {
	index := slices.IndexFunc(preview.Changes, func(change dashboard.Change) bool { return change.Kind == "rerun" })
	if index < 0 {
		return map[string]any{"completed": 0, "failed": 0, "queued": 0, "message": "Nothing to change."}
	}
	target := preview.Changes[index]
	userID := target.UserID
	enabled := func() bool {
		return ctx.Err() == nil && dashboard.AvailableDuringApply(ctx) && p.internationalOnboardingEnabled()
	}
	if !enabled() {
		return map[string]any{"completed": 0, "failed": 1, "queued": 0, "user_id": userID, "status": "failed", "message": "International onboarding stopped because the dashboard or feature was disabled. Nothing was changed."}
	}
	outcome := p.applyInternationalOnboarding(userID, enabled)
	if err := outcome.Err(); err != nil {
		p.reportError("Dashboard international onboarding re-run "+outcome.Status(), "user_id", userID, "requester_id", requesterID, "failed_steps", strings.Join(outcome.FailedSteps(), ", "), "error", err)
	}
	return map[string]any{
		"completed": outcome.Completed(), "failed": outcome.Failed(), "queued": 0,
		"user_id": userID, "status": outcome.Status(), "failed_steps": outcome.FailedSteps(),
		"message": internationalOnboardingRerunMessage("@"+target.Username, outcome),
	}
}
