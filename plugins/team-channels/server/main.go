package main

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	DebugLogging                 bool
	LoggingChannelID             string
	TeamJoinCategories_OnOffBool bool
	DefaultChannels_OnOffBool    bool
	DefaultChannels_Custom       defaultChannelList
}

func (c *configuration) Clone() *configuration {
	clone := *c
	clone.DefaultChannels_Custom = slices.Clone(c.DefaultChannels_Custom)
	return &clone
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationLock sync.RWMutex
	configuration     *configuration
	pluginBot         model.Bot
	workers           *worker.Group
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
	config := &configuration{TeamJoinCategories_OnOffBool: true}
	if err := p.API.LoadPluginConfiguration(config); err != nil {
		return fmt.Errorf("load team and channels configuration: %w", err)
	}
	p.setConfiguration(config.Clone())
	return nil
}

func (p *Plugin) OnActivate() error {
	if err := p.EnsureBot(); err != nil {
		return err
	}
	for _, command := range []*model.Command{
		p.MassAdd_GetCommand(),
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
	switch strings.TrimPrefix(fields[0], "/") {
	case "mass_add":
		return p.MassAdd_ExecuteCommand(c, args)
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
	if member != nil {
		p.queueLeftChannelCategory(member)
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
