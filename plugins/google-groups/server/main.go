package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/googlehttp"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mattermostutil"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	googleDirectoryURL                = "https://admin.googleapis.com/admin/directory/v1"
	googleGroupsSyncServiceAccountKey = "GoogleGroupsSyncServiceAccountKey"
)

type googleDirectoryUser struct {
	ID           string `json:"id"`
	PrimaryEmail string `json:"primaryEmail"`
	Name         struct {
		GivenName  string `json:"givenName"`
		FamilyName string `json:"familyName"`
	} `json:"name"`
}

type configuration struct {
	ErrorChannelID                           string
	AuditChannelID                           string
	AuditLevel                               string
	GroupManagementEnabled                   bool
	ChannelSyncEnabled                       bool
	UsergroupSyncEnabled                     bool
	GoogleGroupsSyncServiceAccountKey        string
	GoogleGroupsSyncAdminEmail               string
	GoogleGroupsSyncFallbackEmail            string
	GoogleGroupsSyncDomain                   string
	GoogleGroupsSyncAlternateDomain          string
	GoogleGroupsSyncAdminUsers               []string
	GoogleGroupsUsergroupSyncs               []googleUsergroupSync
	GoogleGroupsAliases                      []googleGroupAlias
	GoogleGroupsUsergroupSyncReportOnly      bool
	GoogleGroupsUsergroupSyncReportChannelID string
	GoogleGroupsSyncMode                     string
	GoogleGroupsSyncDelaySeconds             int
	GoogleGroupsSyncAddedDMText              string
	GoogleGroupsTeamSyncAddedDMText          string
	GoogleGroupChannelTeamAdminThreshold     int
	GoogleGroupChannelSystemAdminThreshold   int
	GoogleGroupsTeamRemovalTime              string
	GoogleGroupsTeamRemovalWarningDMText     string
	GoogleGroupsTeamRemovalDMText            string

	// teamRemovalSettingsError keeps the plugin activatable while scheduled
	// removals fail closed until the settings are repaired.
	teamRemovalSettingsError error
}

func (c *configuration) Clone() *configuration {
	clone := *c
	clone.GoogleGroupsSyncAdminUsers = slices.Clone(c.GoogleGroupsSyncAdminUsers)
	clone.GoogleGroupsAliases = slices.Clone(c.GoogleGroupsAliases)
	clone.GoogleGroupsUsergroupSyncs = slices.Clone(c.GoogleGroupsUsergroupSyncs)
	for i := range clone.GoogleGroupsUsergroupSyncs {
		clone.GoogleGroupsUsergroupSyncs[i].ExcludedUsers = slices.Clone(c.GoogleGroupsUsergroupSyncs[i].ExcludedUsers)
	}
	return &clone
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationLock       sync.RWMutex
	configuration           *configuration
	usergroupSyncGeneration uint64
	googleSyncWake          chan struct{}
	googleHourlyWake        chan struct{}
	googleUsergroupSyncWake chan struct{}
	teamRemovalWake         chan struct{}
	pluginBot               model.Bot
	workers                 *worker.Group
	reporter                reporting.Reporter
	// configState records the latest configuration load for the dashboard status page.
	configState dashboard.ConfigState
	// adminActionLock serializes dashboard actions on this node.
	adminActionLock sync.Mutex
}

func (p *Plugin) getConfiguration() *configuration {
	p.configurationLock.RLock()
	defer p.configurationLock.RUnlock()
	if p.configuration == nil {
		return &configuration{}
	}
	return p.configuration
}

func (p *Plugin) setConfiguration(config *configuration) {
	p.configurationLock.Lock()
	defer p.configurationLock.Unlock()
	if p.configuration == config && config != nil {
		panic("setConfiguration called with the existing configuration")
	}
	old := p.configuration
	usergroupSettingsChanged := !sameGoogleUsergroupSyncSettings(old, config)
	if usergroupSettingsChanged {
		p.usergroupSyncGeneration++
	}
	p.configuration = config
	if p.googleSyncWake != nil {
		select {
		case p.googleSyncWake <- struct{}{}:
		default:
		}
	}
	if p.teamRemovalWake != nil {
		select {
		case p.teamRemovalWake <- struct{}{}:
		default:
		}
	}
	if p.googleUsergroupSyncWake != nil && usergroupSettingsChanged {
		select {
		case p.googleUsergroupSyncWake <- struct{}{}:
		default:
		}
	}
	if p.googleHourlyWake != nil && config != nil && config.ChannelSyncEnabled &&
		(old == nil || !old.ChannelSyncEnabled) {
		select {
		case p.googleHourlyWake <- struct{}{}:
		default:
		}
	}
}

func sameGoogleUsergroupSyncSettings(a, b *configuration) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.GoogleGroupsSyncServiceAccountKey == b.GoogleGroupsSyncServiceAccountKey &&
		a.UsergroupSyncEnabled == b.UsergroupSyncEnabled &&
		a.GoogleGroupsSyncAdminEmail == b.GoogleGroupsSyncAdminEmail &&
		a.GoogleGroupsSyncFallbackEmail == b.GoogleGroupsSyncFallbackEmail &&
		a.GoogleGroupsSyncDomain == b.GoogleGroupsSyncDomain &&
		a.GoogleGroupsSyncAlternateDomain == b.GoogleGroupsSyncAlternateDomain &&
		a.GoogleGroupsUsergroupSyncReportOnly == b.GoogleGroupsUsergroupSyncReportOnly &&
		a.GoogleGroupsUsergroupSyncReportChannelID == b.GoogleGroupsUsergroupSyncReportChannelID &&
		slices.EqualFunc(a.GoogleGroupsUsergroupSyncs, b.GoogleGroupsUsergroupSyncs, func(a, b googleUsergroupSync) bool {
			return a.Usergroup == b.Usergroup && a.GroupEmail == b.GroupEmail && slices.Equal(a.ExcludedUsers, b.ExcludedUsers)
		})
}

func (p *Plugin) wakeGoogleGroupSync() {
	p.configurationLock.RLock()
	defer p.configurationLock.RUnlock()
	if p.googleSyncWake != nil {
		select {
		case p.googleSyncWake <- struct{}{}:
		default:
		}
	}
}

func (p *Plugin) OnConfigurationChange() error {
	return p.configState.Record(p.loadConfiguration())
}

func (p *Plugin) loadConfiguration() error {
	config := &configuration{
		GoogleGroupChannelTeamAdminThreshold: 30, GoogleGroupChannelSystemAdminThreshold: 100,
		GoogleGroupsSyncMode: "hourly", GoogleGroupsSyncDelaySeconds: 10,
	}
	if err := p.API.LoadPluginConfiguration(config); err != nil {
		return fmt.Errorf("load Google Groups configuration: %w", err)
	}
	if config.GoogleGroupChannelTeamAdminThreshold < 0 ||
		config.GoogleGroupChannelSystemAdminThreshold < config.GoogleGroupChannelTeamAdminThreshold {
		return fmt.Errorf("Google Groups Sync thresholds must be non-negative and the system admin threshold must not be less than the team admin threshold")
	}
	if err := validateGoogleGroupAliases(config.GoogleGroupsAliases); err != nil {
		return fmt.Errorf("invalid Google group alias configuration: %w", err)
	}
	if err := validateGoogleUsergroupSyncs(config.GoogleGroupsUsergroupSyncs); err != nil {
		return fmt.Errorf("invalid Google usergroup sync configuration: %w", err)
	}
	if config.GoogleGroupsUsergroupSyncReportOnly && !model.IsValidId(config.GoogleGroupsUsergroupSyncReportChannelID) {
		return fmt.Errorf("Google usergroup sync report channel must be a valid channel ID")
	}
	if config.GoogleGroupsSyncMode != "hourly" && config.GoogleGroupsSyncMode != "continuous" {
		return fmt.Errorf("Google Groups Sync mode must be hourly or continuous")
	}
	if config.GoogleGroupsSyncDelaySeconds <= 0 ||
		int64(config.GoogleGroupsSyncDelaySeconds) > math.MaxInt64/int64(time.Second) {
		return fmt.Errorf("Google Groups Sync delay must be a positive number of seconds")
	}
	if text := strings.TrimSpace(config.GoogleGroupsSyncAddedDMText); text != "" &&
		(!strings.Contains(text, "{{channel}}") || !strings.Contains(text, "{{creator}}")) {
		return fmt.Errorf("Google Groups sync added DM text must contain {{channel}} and {{creator}}")
	}
	if text := strings.TrimSpace(config.GoogleGroupsTeamSyncAddedDMText); text != "" &&
		(!strings.Contains(text, "{{team}}") || !strings.Contains(text, "{{creator}}")) {
		return fmt.Errorf("Google Groups team sync added DM text must contain {{team}} and {{creator}}")
	}
	config.teamRemovalSettingsError = validateTeamRemovalSettings(config)
	if config.teamRemovalSettingsError != nil {
		p.API.LogError("Invalid scheduled team removal settings; scheduled removals are paused", "error", config.teamRemovalSettingsError.Error())
	}
	p.configurationLock.RLock()
	old := p.configuration
	p.configurationLock.RUnlock()
	p.setConfiguration(config.Clone())
	if old != nil && p.pluginBot.UserId != "" {
		p.auditUsergroupSyncConfigurationChanges(old.GoogleGroupsUsergroupSyncs, config.GoogleGroupsUsergroupSyncs)
	}
	return nil
}

func (p *Plugin) OnActivate() error {
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-groups-bot", DisplayName: "Google Groups Plugin",
		Description: "Reports and manages Google Groups synchronization.",
	})
	if err != nil {
		return err
	}
	p.pluginBot = *account
	for _, command := range []*model.Command{
		{Trigger: "google", AutoComplete: true, AutoCompleteHint: "group add|remove|team|sync|manage ...", AutoCompleteDesc: "Add/remove Google Groups to channels and teams"},
		{Trigger: "ggroup", AutoComplete: true, AutoCompleteHint: "add|remove|team|sync|manage ...", AutoCompleteDesc: "Add/remove Google Groups to channels and teams (alias)"},
	} {
		if appErr := p.API.RegisterCommand(command); appErr != nil {
			return appErr
		}
	}
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		return fmt.Errorf("load usergroup sync time zone: %w", err)
	}
	p.configurationLock.Lock()
	p.googleSyncWake = make(chan struct{}, 1)
	wake := p.googleSyncWake
	p.googleHourlyWake = make(chan struct{}, 1)
	hourlyWake := p.googleHourlyWake
	p.googleUsergroupSyncWake = make(chan struct{}, 1)
	usergroupWake := p.googleUsergroupSyncWake
	p.teamRemovalWake = make(chan struct{}, 1)
	teamRemovalWake := p.teamRemovalWake
	p.configurationLock.Unlock()
	p.workers = worker.Start(context.Background(),
		func(ctx context.Context) { p.runContinuousGoogleGroupSyncs(ctx, wake) },
		func(ctx context.Context) {
			p.runGoogleUsergroupSyncWorker(ctx, usergroupWake, location, nextGoogleUsergroupSyncRun(time.Now(), location))
		},
		func(ctx context.Context) { p.runHourlyGoogleGroupWorker(ctx, hourlyWake) },
		func(ctx context.Context) { p.runTeamRemovalWorker(ctx, teamRemovalWake, location) },
	)
	return nil
}

func (p *Plugin) runHourlyGoogleGroupWorker(ctx context.Context, wake <-chan struct{}) {
	next := nextGoogleGroupSyncRun(time.Now())
	for {
		woken, ok := worker.Wait(ctx, wake, time.Until(next))
		if !ok {
			return
		}
		// A busy lock delays the run instead of skipping it until the next hour.
		var contention googleSyncLockContention
		for {
			p.runGoogleGroupSyncJobsMode(ctx, false, &contention)
			if !contention.busy || time.Now().After(next) {
				break
			}
			if _, ok := worker.Wait(ctx, nil, 30*time.Second); !ok {
				return
			}
		}
		if !woken || !time.Now().Before(next) {
			next = nextGoogleGroupSyncRun(time.Now())
		}
	}
}

func (p *Plugin) OnDeactivate() error {
	if p.workers != nil {
		p.workers.Stop()
	}
	return nil
}

func (p *Plugin) ExecuteCommand(_ *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	fields := strings.Fields(args.Command)
	if len(fields) == 0 {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "Missing command."}, nil
	}
	trigger := strings.TrimPrefix(fields[0], "/")
	config := p.getConfiguration()
	subcommand := ""
	if trigger == "google" && len(fields) > 2 {
		subcommand = fields[2]
	} else if trigger == "ggroup" && len(fields) > 1 {
		subcommand = fields[1]
	}
	if subcommand == "manage" && !config.GroupManagementEnabled ||
		(subcommand != "manage" && !config.ChannelSyncEnabled) {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "This Google Groups feature is disabled."}, nil
	}
	if (trigger == "google" && len(fields) > 3) || (trigger == "ggroup" && len(fields) > 2) {
		_ = p.API.SendEphemeralPost(args.UserId, &model.Post{
			UserId: p.pluginBot.UserId, ChannelId: args.ChannelId,
			Message: fmt.Sprintf("You just sent:\n```text\n%s\n```", args.Command), Type: model.PostTypeEphemeral,
		})
	}
	switch trigger {
	case "google":
		return p.googleGroupCommand(args)
	case "ggroup":
		expanded := *args
		expanded.Command = "/google group " + strings.Join(fields[1:], " ")
		response, err := p.googleGroupCommand(&expanded)
		if response != nil && strings.HasPrefix(response.Text, "Usage: `/google group") {
			response.Text = strings.ReplaceAll(response.Text, "/google group", "/ggroup")
		}
		return response, err
	default:
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: fmt.Sprintf("Unknown command: %s", args.Command)}, nil
	}
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasPrefix(r.URL.Path, "/admin/") {
		p.serveAdminDashboard(w, r)
		return
	}
	config := p.getConfiguration()
	if (r.URL.Path == "/google-groups/usergroup-syncs/run" && !config.UsergroupSyncEnabled) ||
		((r.URL.Path == "/google-groups/syncs/stop" || r.URL.Path == "/google-groups/removals/cancel") && !config.ChannelSyncEnabled) {
		http.Error(w, "This Google Groups feature is disabled.", http.StatusServiceUnavailable)
		return
	}
	switch r.URL.Path {
	case "/google-groups/confirm":
		p.serveGoogleGroupConfirmation(w, r)
	case "/google-groups/syncs":
		p.serveGoogleGroupSyncOverview(w, r)
	case "/google-groups/removals":
		p.serveScheduledTeamRemovalStatus(w, r)
	case "/google-groups/syncs/stop", "/google-groups/usergroup-syncs/run", "/google-groups/removals/cancel":
		p.serveGoogleGroupsConsoleAction(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (p *Plugin) googleRequest(keyName, adminEmail, method, endpoint string, payload, result interface{}) error {
	return p.googleRequestWithScopes(keyName, adminEmail, method, endpoint, payload, result,
		googleCloudIdentityWriteScope, "https://www.googleapis.com/auth/admin.directory.group.readonly",
		"https://www.googleapis.com/auth/admin.directory.user.readonly")
}

func (p *Plugin) googleRequestWithScopes(keyName, adminEmail, method, endpoint string, payload, result interface{}, scopes ...string) error {
	if keyName != googleGroupsSyncServiceAccountKey {
		return fmt.Errorf("unknown Google service account setting %q", keyName)
	}
	return googlehttp.Request(p.getConfiguration().GoogleGroupsSyncServiceAccountKey, adminEmail, method, endpoint, payload, result, scopes)
}

func (p *Plugin) migrationMattermostUser(reference string) (*model.User, error) {
	return mattermostutil.LookupMention(p.API, reference)
}

func validateFysiksektionenEmail(email string) error {
	return mattermostutil.ValidateFysiksektionenEmail(email)
}

func main() {
	plugin.ClientMain(&Plugin{})
}
