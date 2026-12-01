package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	Enabled                                   bool
	ErrorChannelID                            string
	AuditChannelID                            string
	KeycloakEnabled                           bool
	KeycloakAllowInternationalCreation        bool
	MigrationEnabled                          bool
	InternationalStudents_Users               []string
	InternationalStudents_EnglishChannels     []string
	InternationalStudents_DefaultSwedishTeams []string
	InternationalStudents_DefaultEnglishTeams []string
	InternationalStudents_DefaultChannels     []string
	InternationalStudents_OnOffBool           bool
	KeycloakClientID                          string
	KeycloakClientSecret                      string
	KeycloakModerationLogChannelID            string
	KeycloakMigrationGoogleServiceAccountKey  string
	KeycloakMigrationGoogleAdminEmail         string
	KeycloakMigrationDMText                   string
	KeycloakMigrationEmailText                string
	KeycloakMigrationKTHDMText                string
	KeycloakMigrationKTHEmailText             string
	KeycloakMigrationExternalDMText           string
	KeycloakMigrationExternalEmailText        string
	OIDCOnboarding_OnOffBool                  bool
	OIDCOnboarding_DefaultTeams               []string
}

func (c *configuration) Clone() *configuration {
	clone := *c
	clone.InternationalStudents_Users = slices.Clone(c.InternationalStudents_Users)
	clone.InternationalStudents_EnglishChannels = slices.Clone(c.InternationalStudents_EnglishChannels)
	clone.InternationalStudents_DefaultSwedishTeams = slices.Clone(c.InternationalStudents_DefaultSwedishTeams)
	clone.InternationalStudents_DefaultEnglishTeams = slices.Clone(c.InternationalStudents_DefaultEnglishTeams)
	clone.InternationalStudents_DefaultChannels = slices.Clone(c.InternationalStudents_DefaultChannels)
	clone.OIDCOnboarding_DefaultTeams = slices.Clone(c.OIDCOnboarding_DefaultTeams)
	return &clone
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationLock sync.RWMutex
	configuration     *configuration
	pluginBot         model.Bot
	workers           *worker.Group
	reporter          reporting.Reporter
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
		return fmt.Errorf("load identity configuration: %w", err)
	}
	p.setConfiguration(config.Clone())
	return nil
}

func (p *Plugin) OnActivate() error {
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-identity-bot", DisplayName: "f.kth.se-plugin",
		Description: "Reports identity and onboarding actions.",
	})
	if err != nil {
		return err
	}
	p.pluginBot = *account
	if err := p.registerKeycloakCommand(); err != nil {
		return err
	}
	if err := p.API.RegisterCommand(&model.Command{
		Trigger: "force_sync_internationals", AutoComplete: true,
		AutoCompleteDesc: "Re-add international students in this team to configured international channels (team admins only)",
	}); err != nil {
		return err
	}
	p.workers = worker.Start(context.Background(), func(ctx context.Context) {
		for {
			p.runOnboardingRetries(ctx)
			if _, ok := worker.Wait(ctx, nil, 30*time.Second); !ok {
				return
			}
		}
	})
	return nil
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
	switch strings.TrimPrefix(fields[0], "/") {
	case "keycloak":
		config := p.getConfiguration()
		migration := len(fields) > 1 && (fields[1] == "migrate-to-google" || fields[1] == "migrate-to-keycloak")
		if !config.Enabled || (migration && !config.MigrationEnabled) || (!migration && !config.KeycloakEnabled) {
			return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "This identity feature is disabled."}, nil
		}
		return p.keycloakCommand(args)
	case "force_sync_internationals":
		if config := p.getConfiguration(); !config.Enabled || !config.InternationalStudents_OnOffBool {
			return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "International onboarding is disabled."}, nil
		}
		return p.forceSyncInternationals(args)
	default:
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: fmt.Sprintf("Unknown command: %s", args.Command)}, nil
	}
}

func (p *Plugin) UserHasBeenCreated(_ *plugin.Context, user *model.User) {
	if user == nil {
		return
	}
	config := p.getConfiguration()
	if config.Enabled && config.InternationalStudents_OnOffBool {
		if err := p.onboardInternationalStudent(user); err != nil {
			p.reportError("International student setup failed", "user_id", user.Id, "error", err.Error())
		}
	}
	if config.Enabled && config.OIDCOnboarding_OnOffBool {
		if err := p.onboardOIDCUser(user); err != nil {
			p.reportError("OIDC onboarding failed", "user_id", user.Id, "error", err.Error())
		}
	}
}

func (p *Plugin) UserHasJoinedChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	config := p.getConfiguration()
	if config.Enabled && config.InternationalStudents_OnOffBool {
		p.handleInternationalStudentJoinedChannel(member, config)
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
