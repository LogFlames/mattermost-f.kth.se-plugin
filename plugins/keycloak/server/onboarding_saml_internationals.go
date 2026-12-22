package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/defaultchannels"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mattermostutil"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/onboarding"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

const internationalStudentsUsersKey = "internationalstudents_users"

var internationalStudentsConfigLock sync.Mutex

func (p *Plugin) internationalOnboardingEnabled() bool {
	config := p.getConfiguration()
	return config.InternationalStudents_OnOffBool
}

// errInternationalOnboardingDisabled stops onboarding when the feature or the
// requesting surface becomes unavailable.
var errInternationalOnboardingDisabled = errors.New("international onboarding is disabled")

type internationalOnboardingStep struct {
	Name string
	Err  error
}

// internationalOnboardingOutcome records each onboarding step so callers can
// distinguish complete, partial, and failed runs.
type internationalOnboardingOutcome struct {
	Steps []internationalOnboardingStep
}

func (o internationalOnboardingOutcome) Completed() int {
	completed := 0
	for _, step := range o.Steps {
		if step.Err == nil {
			completed++
		}
	}
	return completed
}

func (o internationalOnboardingOutcome) Failed() int { return len(o.Steps) - o.Completed() }

func (o internationalOnboardingOutcome) FailedSteps() []string {
	failed := []string{}
	for _, step := range o.Steps {
		if step.Err != nil {
			failed = append(failed, step.Name)
		}
	}
	return failed
}

// Status is "succeeded", "partial", or "failed".
func (o internationalOnboardingOutcome) Status() string {
	switch {
	case o.Failed() == 0:
		return "succeeded"
	case o.Completed() == 0:
		return "failed"
	default:
		return "partial"
	}
}

func (o internationalOnboardingOutcome) Err() error {
	var errs []error
	for _, step := range o.Steps {
		if step.Err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", step.Name, step.Err))
		}
	}
	return errors.Join(errs...)
}

// onboardNewInternationalStudent runs automatic onboarding for a newly created
// user. A Keycloak lookup failure skips onboarding entirely.
func (p *Plugin) onboardNewInternationalStudent(user *model.User) {
	if user == nil || !user.IsSAMLUser() {
		return
	}
	international, err := p.isActuallyInternational(user.Email)
	if err != nil {
		p.reportError("International student onboarding skipped because the Keycloak lookup failed. A system admin can re-run international onboarding for this user from the admin dashboard", "user_id", user.Id, "error", err)
		return
	}
	if !international {
		return
	}
	outcome := p.applyInternationalOnboarding(user.Id, p.internationalOnboardingEnabled)
	if err := outcome.Err(); err != nil {
		p.reportError("International student onboarding "+outcome.Status()+". A system admin can re-run international onboarding for this user from the admin dashboard", "user_id", user.Id, "failed_steps", strings.Join(outcome.FailedSteps(), ", "), "error", err)
	}
}

// validateInternationalOnboardingTarget rejects accounts that automatic
// onboarding never handles. Its messages are safe to show to admins.
func validateInternationalOnboardingTarget(user *model.User) error {
	switch {
	case user == nil || user.DeleteAt != 0:
		return fmt.Errorf("the Mattermost account is deactivated")
	case user.IsBot:
		return fmt.Errorf("bots cannot be onboarded")
	case !user.IsSAMLUser():
		return fmt.Errorf("international onboarding only applies to SAML users")
	}
	return nil
}

// applyInternationalOnboarding runs every idempotent onboarding step for a user
// already confirmed international. enabled is rechecked between changes.
func (p *Plugin) applyInternationalOnboarding(userID string, enabled func() bool) internationalOnboardingOutcome {
	outcome := internationalOnboardingOutcome{}
	configuration := p.getConfiguration()
	skipRemaining := func(names ...string) internationalOnboardingOutcome {
		for _, name := range names {
			outcome.Steps = append(outcome.Steps, internationalOnboardingStep{Name: name, Err: errInternationalOnboardingDisabled})
		}
		return outcome
	}

	teams, err := p.internationalOnboardingTeams(configuration)
	if err == nil {
		err = onboarding.AddUserToTeams(p.API, userID, teams, enabled)
	}
	outcome.Steps = append(outcome.Steps, internationalOnboardingStep{Name: "teams", Err: err})
	if !enabled() {
		return skipRemaining("channels", "tracking", "muting")
	}

	err = p.addInternationalStudentToChannels(userID, configuration.InternationalStudents_DefaultChannels, enabled)
	outcome.Steps = append(outcome.Steps, internationalOnboardingStep{Name: "channels", Err: err})
	if !enabled() {
		return skipRemaining("tracking", "muting")
	}

	outcome.Steps = append(outcome.Steps, internationalOnboardingStep{Name: "tracking", Err: p.addInternationalStudentToConfig(userID)})
	if !enabled() {
		return skipRemaining("muting")
	}

	outcome.Steps = append(outcome.Steps, internationalOnboardingStep{Name: "muting", Err: p.muteExistingDefaultChannels(userID, enabled)})
	return outcome
}

func (p *Plugin) internationalOnboardingTeams(configuration *configuration) ([]*model.Team, error) {
	englishTeams, err := onboarding.GetTeams(p.API, configuration.InternationalStudents_DefaultEnglishTeams)
	if err != nil {
		return nil, err
	}
	swedishTeams, err := onboarding.GetTeams(p.API, configuration.InternationalStudents_DefaultSwedishTeams)
	if err != nil {
		return nil, err
	}
	teams := make([]*model.Team, 0, len(englishTeams)+len(swedishTeams))
	seen := map[string]bool{}
	for _, team := range append(englishTeams, swedishTeams...) {
		if !seen[team.Id] {
			seen[team.Id] = true
			teams = append(teams, team)
		}
	}
	return teams, nil
}

func (p *Plugin) isActuallyInternational(email string) (bool, error) {
	if email == "" {
		return false, fmt.Errorf("user has no email address")
	}

	configuration := p.getConfiguration()
	if configuration.KeycloakClientID == "" || configuration.KeycloakClientSecret == "" {
		return false, fmt.Errorf("Keycloak client credentials are not configured")
	}

	token, err := p.getKeycloakAccessToken(configuration.KeycloakClientID, configuration.KeycloakClientSecret)
	if err != nil {
		return false, err
	}

	endpoint := fmt.Sprintf("%s/admin/realms/%s/users", keycloakURL, url.PathEscape(keycloakRealm))
	query := url.Values{"email": {email}, "exact": {"true"}}
	request, err := http.NewRequest(http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return false, fmt.Errorf("create Keycloak request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)

	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return false, fmt.Errorf("call Keycloak: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return false, fmt.Errorf("Keycloak returned HTTP %d", response.StatusCode)
	}

	// note: Keycloak is configured to have username=email, so duplicate users are impossible
	var users []struct {
		Attributes map[string][]string `json:"attributes"`
	}
	if err := json.NewDecoder(response.Body).Decode(&users); err != nil {
		return false, fmt.Errorf("decode Keycloak response: %w", err)
	}

	for _, keycloakUser := range users {
		if slices.Contains(keycloakUser.Attributes["isActuallyInternational"], "Yes") {
			return true, nil
		}
	}
	return false, nil
}

func (p *Plugin) addInternationalStudentToChannels(userID string, channelIDs []string, enabled func() bool) error {
	var firstErr error
	seen := make(map[string]bool, len(channelIDs))
	for _, channelID := range channelIDs {
		if !enabled() {
			return mattermostutil.FirstError(firstErr, errInternationalOnboardingDisabled)
		}
		if seen[channelID] {
			continue
		}
		seen[channelID] = true
		if _, err := p.API.GetChannelMember(channelID, userID); err != nil {
			if err.StatusCode != http.StatusNotFound {
				firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("check membership in channel %q: %w", channelID, err))
				continue
			}
			if !enabled() {
				return mattermostutil.FirstError(firstErr, errInternationalOnboardingDisabled)
			}
			if _, err := p.API.AddChannelMember(channelID, userID); err != nil {
				member, membershipErr := p.API.GetChannelMember(channelID, userID)
				if membershipErr != nil || member == nil {
					firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("add user to channel %q: %w", channelID, err))
					continue
				}
			}
		}
		if !enabled() {
			return mattermostutil.FirstError(firstErr, errInternationalOnboardingDisabled)
		}
		if err := defaultchannels.QueueCategoryPlacement(p.API, userID, channelID); err != nil {
			firstErr = mattermostutil.FirstError(firstErr, fmt.Errorf("queue category for channel %q: %w", channelID, err))
		}
	}
	return firstErr
}

func (p *Plugin) handleInternationalStudentJoinedChannel(channelMember *model.ChannelMember, configuration *configuration) {
	if channelMember == nil || !slices.Contains(configuration.InternationalStudents_Users, channelMember.UserId) {
		return
	}

	channel, err := p.API.GetChannel(channelMember.ChannelId)
	if err != nil {
		p.reportError("Could not inspect international student channel membership", "channel_id", channelMember.ChannelId, "user_id", channelMember.UserId, "error", err)
		return
	}
	if channel == nil || channel.Type != model.ChannelTypeOpen || channel.DeleteAt != 0 ||
		!slices.Contains(configuration.InternationalStudents_DefaultSwedishTeams, channel.TeamId) ||
		slices.Contains(configuration.InternationalStudents_EnglishChannels, channel.Id) {
		return
	}
	defaults, defaultsErr := defaultchannels.GetDefaultChannels(p.API)
	if defaultsErr != nil {
		p.reportError("Could not load default channels for international student", "user_id", channelMember.UserId, "error", defaultsErr)
		return
	}
	if !p.isDefaultPublicInternationalStudentChannel(channel, configuration, defaults.ChannelIDs) {
		return
	}
	if err := p.muteChannelForUser(channelMember.ChannelId, channelMember.UserId); err != nil {
		p.reportError("Could not mute international student channel", "channel_id", channelMember.ChannelId, "user_id", channelMember.UserId, "error", err)
	}
}

func (p *Plugin) addInternationalStudentToConfig(userID string) error {
	internationalStudentsConfigLock.Lock()
	defer internationalStudentsConfigLock.Unlock()

	lock, err := cluster.NewMutex(p.API, "international_students_config")
	if err != nil {
		return err
	}
	lock.Lock()
	defer lock.Unlock()

	var current configuration
	settings := p.API.GetPluginConfig()
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &current); err != nil {
		return err
	}
	if slices.Contains(current.InternationalStudents_Users, userID) {
		return nil
	}

	current.InternationalStudents_Users = append(current.InternationalStudents_Users, userID)
	updated := clonePluginSettings(settings)
	updated[internationalStudentsUsersKey] = stringsToAny(current.InternationalStudents_Users)
	if err := p.API.SavePluginConfig(updated); err != nil {
		return err
	}
	return nil
}

func (p *Plugin) muteExistingDefaultChannels(userID string, enabled func() bool) error {
	configuration := p.getConfiguration()
	if len(configuration.InternationalStudents_DefaultSwedishTeams) == 0 {
		return nil
	}
	defaults, err := defaultchannels.GetDefaultChannels(p.API)
	if err != nil {
		return fmt.Errorf("load default channels for international student: %w", err)
	}
	teams, err := onboarding.GetTeams(p.API, configuration.InternationalStudents_DefaultSwedishTeams)
	if err != nil {
		return err
	}
	for _, team := range teams {
		if !enabled() {
			return errInternationalOnboardingDisabled
		}
		member, memberErr := p.API.GetTeamMember(team.Id, userID)
		if memberErr != nil {
			if memberErr.StatusCode == http.StatusNotFound {
				continue
			}
			return fmt.Errorf("get membership in team %q: %w", team.Name, memberErr)
		}
		if member == nil || member.DeleteAt != 0 {
			continue
		}
		for page := 0; ; page++ {
			channels, err := p.API.GetPublicChannelsForTeam(team.Id, page, 100)
			if err != nil {
				return fmt.Errorf("get public channels for team %q: %w", team.Name, err)
			}
			for _, channel := range channels {
				if !enabled() {
					return errInternationalOnboardingDisabled
				}
				if !p.isDefaultPublicInternationalStudentChannel(channel, configuration, defaults.ChannelIDs) {
					continue
				}
				if _, err := p.API.GetChannelMember(channel.Id, userID); err != nil {
					if err.StatusCode == http.StatusNotFound {
						if channel.Name == model.DefaultChannelName || defaults.Enabled {
							return fmt.Errorf("waiting for default channel membership in %q", channel.Name)
						}
						continue
					}
					return fmt.Errorf("get membership in channel %q: %w", channel.Name, err)
				}
				if err := p.muteChannelForUser(channel.Id, userID); err != nil {
					return fmt.Errorf("mute channel %q: %w", channel.Name, err)
				}
			}
			if len(channels) < 100 {
				break
			}
		}
	}
	return nil
}

func (p *Plugin) isDefaultPublicInternationalStudentChannel(channel *model.Channel, configuration *configuration, defaults []string) bool {
	if channel == nil || channel.Type != model.ChannelTypeOpen || channel.DeleteAt != 0 {
		return false
	}
	team, err := p.API.GetTeam(channel.TeamId)
	if err != nil || team == nil {
		return false
	}
	if !slices.Contains(configuration.InternationalStudents_DefaultSwedishTeams, team.Id) {
		return false
	}
	if channel.Name == model.DefaultChannelName {
		return !slices.Contains(configuration.InternationalStudents_EnglishChannels, channel.Id)
	}
	return slices.Contains(defaults, channel.Id) &&
		!slices.Contains(configuration.InternationalStudents_EnglishChannels, channel.Id)
}

func (p *Plugin) muteChannelForUser(channelID, userID string) *model.AppError {
	member, err := p.API.GetChannelMember(channelID, userID)
	if err != nil {
		return err
	}
	if member == nil {
		return model.NewAppError("muteChannelForUser", "channel member lookup returned no member", nil, "", http.StatusNotFound)
	}
	if member.IsChannelMuted() {
		return nil
	}
	notifyProps := make(map[string]string, len(member.NotifyProps)+1)
	for key, value := range member.NotifyProps {
		notifyProps[key] = value
	}
	notifyProps[model.MarkUnreadNotifyProp] = model.ChannelMarkUnreadMention
	_, err = p.API.UpdateChannelMemberNotifications(channelID, userID, notifyProps)
	return err
}

func clonePluginSettings(settings map[string]any) map[string]any {
	updated := make(map[string]any, len(settings)+1)
	for key, value := range settings {
		if strings.EqualFold(key, internationalStudentsUsersKey) {
			continue
		}
		updated[key] = value
	}
	return updated
}

func stringsToAny(values []string) []any {
	result := make([]any, len(values))
	for i, value := range values {
		result[i] = value
	}
	return result
}
