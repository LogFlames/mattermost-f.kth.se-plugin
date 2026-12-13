package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	ErrorChannelID                     string
	AuditChannelID                     string
	AuditLevel                         string
	TeamCommandsEnabled                bool
	MassAddEnabled                     bool
	CategoriesEnabled                  bool
	TeamLeaveCleanupEnabled            bool
	TeamJoinCategories_OnOffBool       bool
	DefaultChannels_OnOffBool          bool
	DefaultChannels_Custom             defaultChannelList
	DefaultChannels_JoinLeaveFreeTeams []string
}

func (c *configuration) Clone() *configuration {
	clone := *c
	clone.DefaultChannels_Custom = slices.Clone(c.DefaultChannels_Custom)
	clone.DefaultChannels_JoinLeaveFreeTeams = slices.Clone(c.DefaultChannels_JoinLeaveFreeTeams)
	return &clone
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationLock sync.RWMutex
	configuration     *configuration
	settingsBaseline  *configuration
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
	p.configurationLock.RLock()
	previous := p.configuration
	if p.settingsBaseline != nil {
		previous = p.settingsBaseline
	}
	p.configurationLock.RUnlock()
	config := &configuration{}
	if err := p.API.LoadPluginConfiguration(config); err != nil {
		return fmt.Errorf("load team and channels configuration: %w", err)
	}
	p.setConfiguration(config.Clone())
	if len(config.DefaultChannels_JoinLeaveFreeTeams) == 0 &&
		(previous == nil || len(previous.DefaultChannels_JoinLeaveFreeTeams) == 0) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.queueDefaultChannelSettings(ctx, previous); err != nil {
		p.configurationLock.Lock()
		if p.settingsBaseline == nil {
			p.settingsBaseline = previous
		}
		p.configurationLock.Unlock()
		return fmt.Errorf("queue default channel settings: %w", err)
	}
	p.configurationLock.Lock()
	p.settingsBaseline = nil
	p.configurationLock.Unlock()
	return nil
}

func (p *Plugin) OnActivate() error {
	if err := p.EnsureBot(); err != nil {
		return err
	}
	for _, command := range []*model.Command{
		p.massAddCommand(),
		{Trigger: "force_sync_categories", AutoComplete: true, AutoCompleteDesc: "Sync default categories for all public and private channels in this team (team admins only)"},
		{Trigger: "default_channel", AutoComplete: true, AutoCompleteHint: "set|unset|list", AutoCompleteDesc: "Manage this team's default channels (team admins only)"},
		{Trigger: "team", AutoComplete: true, AutoCompleteHint: "join|leave|list", AutoCompleteDesc: "Join, leave, or list teams"},
		{Trigger: "member", AutoComplete: true, AutoCompleteHint: "add|remove @<user> [team]", AutoCompleteDesc: "Add or remove a member from a team (team admins only)"},
	} {
		if err := p.API.RegisterCommand(command); err != nil {
			return err
		}
	}
	return p.startWorkers()
}

func (p *Plugin) ExecuteCommand(c *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	fields := strings.Fields(args.Command)
	if len(fields) == 0 {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "Missing command."}, nil
	}
	config := p.getConfiguration()
	command := strings.TrimPrefix(fields[0], "/")
	enabled := true
	switch command {
	case "mass_add":
		enabled = config.MassAddEnabled
	case "force_sync_categories":
		enabled = config.CategoriesEnabled
	case "default_channel":
		enabled = config.DefaultChannels_OnOffBool
	case "team", "member":
		enabled = config.TeamCommandsEnabled
	}
	if !enabled {
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: "This team and channels feature is disabled."}, nil
	}
	switch command {
	case "mass_add":
		return p.executeMassAddCommand(args)
	case "force_sync_categories":
		return p.forceSyncCategories(args)
	case "default_channel":
		return p.defaultChannelCommand(args)
	case "team":
		return p.teamCommand(args)
	case "member":
		return p.memberCommand(args)
	default:
		return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: fmt.Sprintf("Unknown command: %s", args.Command)}, nil
	}
}

func (p *Plugin) UserHasLeftChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if config := p.getConfiguration(); member != nil && config.CategoriesEnabled {
		p.queueLeftChannelCategory(member)
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
