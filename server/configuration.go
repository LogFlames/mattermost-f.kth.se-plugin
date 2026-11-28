package main

import (
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

// configuration captures the plugin's external configuration as exposed in the Mattermost server
// configuration, as well as values computed from the configuration. Any public fields will be
// deserialized from the Mattermost server configuration in OnConfigurationChange.
//
// As plugins are inherently concurrent (hooks being called asynchronously), and the plugin
// configuration can change at any time, access to the configuration must be synchronized. The
// strategy used in this plugin is to guard a pointer to the configuration, and clone the entire
// struct whenever it changes. You may replace this with whatever strategy you choose.
//
// If you add non-reference types to your configuration struct, be sure to rewrite Clone as a deep
// copy appropriate for your types.
type configuration struct {
	ConvertToTextEmojies bool
	DebugLogging         bool
	LoggingChannelID     string

	JoinLeaveFree_OnOffBool bool
	JoinLeaveFree_BotUserId string

	ModeratorBot_OnOffBool bool
	ModeratorBot_Channels  []string

	Reactions_OnOffBool bool

	TeamJoinCategories_OnOffBool bool

	DefaultChannels_OnOffBool bool
	DefaultChannels_Custom    defaultChannelList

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
	GoogleGroupsSyncServiceAccountKey         string
	GoogleGroupsSyncAdminEmail                string
	GoogleGroupsSyncFallbackEmail             string
	GoogleGroupsSyncDomain                    string
	GoogleGroupsSyncAlternateDomain           string
	GoogleGroupsSyncAdminUsers                []string
	GoogleGroupsUsergroupSyncs                []googleUsergroupSync
	GoogleGroupsUsergroupSyncReportOnly       bool
	GoogleGroupsUsergroupSyncReportChannelID  string
	GoogleGroupsSyncMode                      string
	GoogleGroupsSyncDelaySeconds              int
	GoogleGroupChannelTeamAdminThreshold      int
	GoogleGroupChannelSystemAdminThreshold    int

	OIDCOnboarding_OnOffBool    bool
	OIDCOnboarding_DefaultTeams []string

	TranslatorBot_OnOffBool               bool
	TranslatorBot_APIKey                  string
	TranslatorBot_MistralModel            mistralModelSettings
	TranslatorBot_SystemPrompt            string
	TranslatorBot_UserPrompt              string
	TranslatorBot_ErrorChannelID          string
	TranslatorBot_AuditChannelID          string
	TranslatorBot_Dictionary              string
	TranslatorBot_Custom_ChannelList      []translatorChannel
	TranslatorBot_Custom_ExcludedChannels []string
}

// Clone shallow copies the configuration. Your implementation may require a deep copy if
// your configuration has reference types.
func (c *configuration) Clone() *configuration {
	var clone = *c

	clone.ModeratorBot_Channels = make([]string, len(c.ModeratorBot_Channels))
	copy(clone.ModeratorBot_Channels, c.ModeratorBot_Channels)

	clone.DefaultChannels_Custom = slices.Clone(c.DefaultChannels_Custom)
	clone.InternationalStudents_Users = slices.Clone(c.InternationalStudents_Users)
	clone.InternationalStudents_EnglishChannels = slices.Clone(c.InternationalStudents_EnglishChannels)
	clone.InternationalStudents_DefaultSwedishTeams = slices.Clone(c.InternationalStudents_DefaultSwedishTeams)
	clone.InternationalStudents_DefaultEnglishTeams = slices.Clone(c.InternationalStudents_DefaultEnglishTeams)
	clone.InternationalStudents_DefaultChannels = slices.Clone(c.InternationalStudents_DefaultChannels)
	clone.OIDCOnboarding_DefaultTeams = slices.Clone(c.OIDCOnboarding_DefaultTeams)
	clone.GoogleGroupsSyncAdminUsers = slices.Clone(c.GoogleGroupsSyncAdminUsers)
	clone.GoogleGroupsUsergroupSyncs = slices.Clone(c.GoogleGroupsUsergroupSyncs)
	for i := range clone.GoogleGroupsUsergroupSyncs {
		clone.GoogleGroupsUsergroupSyncs[i].ExcludedUsers = slices.Clone(c.GoogleGroupsUsergroupSyncs[i].ExcludedUsers)
	}
	clone.TranslatorBot_Custom_ChannelList = slices.Clone(c.TranslatorBot_Custom_ChannelList)
	clone.TranslatorBot_Custom_ExcludedChannels = slices.Clone(c.TranslatorBot_Custom_ExcludedChannels)

	return &clone
}

// getConfiguration retrieves the active configuration under lock, making it safe to use
// concurrently. The active configuration may change underneath the client of this method, but
// the struct returned by this API call is considered immutable.
func (p *Plugin) getConfiguration() *configuration {
	p.configurationLock.RLock()
	defer p.configurationLock.RUnlock()

	if p.configuration == nil {
		return &configuration{}
	}

	return p.configuration
}

// setConfiguration replaces the active configuration under lock.
//
// Do not call setConfiguration while holding the configurationLock, as sync.Mutex is not
// reentrant. In particular, avoid using the plugin API entirely, as this may in turn trigger a
// hook back into the plugin. If that hook attempts to acquire this lock, a deadlock may occur.
//
// This method panics if setConfiguration is called with the existing configuration. This almost
// certainly means that the configuration was modified without being cloned and may result in
// an unsafe access.
func (p *Plugin) setConfiguration(configuration *configuration) {
	p.configurationLock.Lock()
	defer p.configurationLock.Unlock()

	if configuration != nil && p.configuration == configuration {
		// Ignore assignment if the configuration struct is empty. Go will optimize the
		// allocation for same to point at the same memory address, breaking the check
		// above.
		if reflect.ValueOf(*configuration).NumField() == 0 {
			return
		}

		panic("setConfiguration called with the existing configuration")
	}

	oldConfiguration := p.configuration
	p.configuration = configuration
	if p.googleSyncWake != nil {
		select {
		case p.googleSyncWake <- struct{}{}:
		default:
		}
	}
	if p.googleUsergroupSyncWake != nil && !sameGoogleUsergroupSyncSettings(oldConfiguration, configuration) {
		select {
		case p.googleUsergroupSyncWake <- struct{}{}:
		default:
		}
	}
}

func sameGoogleUsergroupSyncSettings(a, b *configuration) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.GoogleGroupsSyncServiceAccountKey == b.GoogleGroupsSyncServiceAccountKey &&
		a.GoogleGroupsSyncAdminEmail == b.GoogleGroupsSyncAdminEmail &&
		a.GoogleGroupsSyncFallbackEmail == b.GoogleGroupsSyncFallbackEmail &&
		a.GoogleGroupsSyncDomain == b.GoogleGroupsSyncDomain &&
		a.GoogleGroupsSyncAlternateDomain == b.GoogleGroupsSyncAlternateDomain &&
		a.GoogleGroupsUsergroupSyncReportOnly == b.GoogleGroupsUsergroupSyncReportOnly &&
		a.GoogleGroupsUsergroupSyncReportChannelID == b.GoogleGroupsUsergroupSyncReportChannelID &&
		reflect.DeepEqual(a.GoogleGroupsUsergroupSyncs, b.GoogleGroupsUsergroupSyncs)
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

// OnConfigurationChange is invoked when configuration changes may have been made.
func (p *Plugin) OnConfigurationChange() error {
	configuration := &configuration{
		TeamJoinCategories_OnOffBool:           true,
		GoogleGroupChannelTeamAdminThreshold:   30,
		GoogleGroupChannelSystemAdminThreshold: 100,
		GoogleGroupsSyncMode:                   "hourly",
		GoogleGroupsSyncDelaySeconds:           10,
	}

	// Load the public configuration fields from the Mattermost server configuration.
	if err := p.API.LoadPluginConfiguration(configuration); err != nil {
		return errors.Wrap(err, "failed to load plugin configuration")
	}

	if configuration.GoogleGroupChannelTeamAdminThreshold < 0 ||
		configuration.GoogleGroupChannelSystemAdminThreshold < configuration.GoogleGroupChannelTeamAdminThreshold {
		return errors.New("Google Groups Sync thresholds must be non-negative and the system admin threshold must not be less than the team admin threshold")
	}
	if err := validateGoogleUsergroupSyncs(configuration.GoogleGroupsUsergroupSyncs); err != nil {
		return errors.Wrap(err, "invalid Google usergroup sync configuration")
	}
	if configuration.GoogleGroupsUsergroupSyncReportOnly && !model.IsValidId(configuration.GoogleGroupsUsergroupSyncReportChannelID) {
		return errors.New("Google usergroup sync report channel must be a valid channel ID")
	}
	if configuration.GoogleGroupsSyncMode != "hourly" && configuration.GoogleGroupsSyncMode != "continuous" {
		return errors.New("Google Groups Sync mode must be hourly or continuous")
	}
	if configuration.GoogleGroupsSyncDelaySeconds <= 0 ||
		int64(configuration.GoogleGroupsSyncDelaySeconds) > math.MaxInt64/int64(time.Second) {
		return errors.New("Google Groups Sync delay must be a positive number of seconds")
	}

	p.setConfiguration(configuration)

	if configuration.TranslatorBot_OnOffBool {
		if err := validateTranslatorConfiguration(configuration); err != nil {
			return err
		}
	}

	if configuration.JoinLeaveFree_OnOffBool {
		if err := p.JoinLeaveFree_SetupChannelIds(); err != nil {
			return err
		}
	}

	if configuration.ModeratorBot_OnOffBool {
		p.moderator_channels = make(map[string]bool)
		for _, channelID := range configuration.ModeratorBot_Channels {
			p.moderator_channels[channelID] = true
		}
	} else {
		p.moderator_channels = make(map[string]bool)
	}

	return nil
}
