package main

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	ErrorChannelID                                string
	AuditChannelID                                string
	AuditLevel                                    string
	KeycloakEnabled                               bool
	KeycloakAllowInternationalCreation            bool
	MigrationEnabled                              bool
	InternationalStudents_Users                   []string
	InternationalStudents_EnglishChannels         []string
	InternationalStudents_DefaultSwedishTeams     []string
	InternationalStudents_DefaultEnglishTeams     []string
	InternationalStudents_DefaultChannels         []string
	InternationalStudents_OnOffBool               bool
	InternationalStudents_ForceSyncCommandEnabled bool
	KeycloakClientID                              string
	KeycloakClientSecret                          string
	KeycloakModerationLogChannelID                string
	KeycloakMigrationGoogleServiceAccountKey      string
	KeycloakMigrationGoogleAdminEmail             string
	KeycloakMigrationDMText                       string
	KeycloakMigrationEmailText                    string
	KeycloakMigrationKTHDMText                    string
	KeycloakMigrationKTHEmailText                 string
	KeycloakMigrationExternalDMText               string
	KeycloakMigrationExternalEmailText            string
}

func (c *configuration) Clone() *configuration {
	clone := *c
	clone.InternationalStudents_Users = slices.Clone(c.InternationalStudents_Users)
	clone.InternationalStudents_EnglishChannels = slices.Clone(c.InternationalStudents_EnglishChannels)
	clone.InternationalStudents_DefaultSwedishTeams = slices.Clone(c.InternationalStudents_DefaultSwedishTeams)
	clone.InternationalStudents_DefaultEnglishTeams = slices.Clone(c.InternationalStudents_DefaultEnglishTeams)
	clone.InternationalStudents_DefaultChannels = slices.Clone(c.InternationalStudents_DefaultChannels)
	return &clone
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationLock sync.RWMutex
	configuration     *configuration
	pluginBot         model.Bot
	reporter          reporting.Reporter
	configState       dashboard.ConfigState
	// adminActionLock serializes dashboard account actions on this node.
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
	if config != nil && config == p.configuration {
		panic("setConfiguration called with the existing configuration")
	}
	p.configuration = config
}

func (p *Plugin) OnConfigurationChange() error {
	config := &configuration{}
	if err := p.API.LoadPluginConfiguration(config); err != nil {
		return p.configState.Record(fmt.Errorf("load Keycloak configuration: %w", err))
	}
	p.setConfiguration(config.Clone())
	return p.configState.Record(p.syncForceSyncInternationalsCommand())
}

func (p *Plugin) OnActivate() error {
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-keycloak-bot", DisplayName: "f.kth.se-plugin",
		Description: "Reports Keycloak and international onboarding actions.",
	})
	if err != nil {
		return err
	}
	p.pluginBot = *account
	if err := p.registerKeycloakCommand(); err != nil {
		return err
	}
	return p.syncForceSyncInternationalsCommand()
}

func (p *Plugin) ExecuteCommand(_ *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	fields := strings.Fields(args.Command)
	if len(fields) == 0 {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "Missing command."}, nil
	}
	switch strings.TrimPrefix(fields[0], "/") {
	case "keycloak":
		config := p.getConfiguration()
		migration := len(fields) > 1 && (fields[1] == "migrate-to-google" || fields[1] == "migrate-to-keycloak")
		if migration && !config.MigrationEnabled || !migration && !config.KeycloakEnabled {
			return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "This Keycloak feature is disabled."}, nil
		}
		return p.keycloakCommand(args)
	case forceSyncInternationalsTrigger:
		return p.forceSyncInternationals(args)
	default:
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: fmt.Sprintf("Unknown command: %s", args.Command)}, nil
	}
}

func (p *Plugin) UserHasBeenCreated(_ *plugin.Context, user *model.User) {
	if user == nil {
		return
	}
	if p.internationalOnboardingEnabled() {
		p.onboardNewInternationalStudent(user)
	}
}

func (p *Plugin) UserHasJoinedChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	config := p.getConfiguration()
	if config.InternationalStudents_OnOffBool {
		p.handleInternationalStudentJoinedChannel(member, config)
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
