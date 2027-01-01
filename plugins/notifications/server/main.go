package main

import (
	"fmt"
	"net/http"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/channelselector"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	NotificationFreeEnabled           bool
	NotificationFreeIncludeTownSquare bool
	MutedChannelEnabled               bool
	MutedChannelIncludeTownSquare     bool
	NewUserNotificationsEnabled       bool
	ErrorChannelID                    string
	AuditChannelID                    string
	AuditLevel                        string
}

func (c configuration) notificationFree() channelselector.Config {
	return channelselector.Config{
		Enabled: c.NotificationFreeEnabled, IncludeTownSquare: c.NotificationFreeIncludeTownSquare,
		ErrorChannelID: c.ErrorChannelID, AuditChannelID: c.AuditChannelID, AuditLevel: c.AuditLevel,
	}
}

func (c configuration) mutedChannel() channelselector.Config {
	return channelselector.Config{
		Enabled: c.MutedChannelEnabled, IncludeTownSquare: c.MutedChannelIncludeTownSquare,
		ErrorChannelID: c.ErrorChannelID, AuditChannelID: c.AuditChannelID, AuditLevel: c.AuditLevel,
	}
}

type Plugin struct {
	plugin.MattermostPlugin
	lifecycleMu       sync.Mutex
	mu                sync.RWMutex
	config            configuration
	botID             string
	notificationFree  *channelselector.Feature
	mutedChannel      *channelselector.Feature
	notificationLocks [64]sync.Mutex
	reporter          reporting.Reporter
	configState       dashboard.ConfigState
}

func (p *Plugin) OnConfigurationChange() error {
	return p.configState.Record(p.loadConfiguration())
}

func (p *Plugin) loadConfiguration() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var config configuration
	if err := p.API.LoadPluginConfiguration(&config); err != nil {
		return fmt.Errorf("load notifications configuration: %w", err)
	}
	p.config = config
	if p.notificationFree != nil {
		p.notificationFree.Configure(config.notificationFree())
	}
	if p.mutedChannel != nil {
		p.mutedChannel.Configure(config.mutedChannel())
	}
	return nil
}

func (p *Plugin) OnActivate() error {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-notifications-bot", DisplayName: "f.kth.se-plugin",
		Description: "Reports notifications plugin errors and audit events.",
	})
	if err != nil {
		return err
	}
	selector, err := bot.EnsureAllowExisting(p.API, model.Bot{
		Username: "notification-free-bot", DisplayName: "Notification-free channel 🔕 (if I am admin)",
		Description: "If I am a channel admin here, all notifications are disabled for this channel. Recommended channel suffix: (🔕)",
	})
	if err != nil {
		return err
	}
	mutedSelector, err := bot.EnsureAllowExisting(p.API, model.Bot{
		Username: "muted-channel-bot", DisplayName: "Muted channel (if I am admin)",
		Description: "If I am a channel admin here, this channel is muted for its members.",
	})
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.botID = account.UserId
	p.notificationFree = channelselector.New(p.API, p.config.notificationFree(), selector.UserId, p.botID, p.notificationFreeDefinition())
	p.mutedChannel = channelselector.New(p.API, p.config.mutedChannel(), mutedSelector.UserId, p.botID, p.mutedChannelDefinition())
	p.mu.Unlock()
	if err := p.notificationFree.Start(); err != nil {
		p.mu.Lock()
		p.botID = ""
		p.notificationFree = nil
		p.mutedChannel = nil
		p.mu.Unlock()
		return err
	}
	if err := p.mutedChannel.Start(); err != nil {
		p.notificationFree.Stop()
		p.mu.Lock()
		p.botID = ""
		p.notificationFree = nil
		p.mutedChannel = nil
		p.mu.Unlock()
		return err
	}
	return nil
}

func (p *Plugin) OnDeactivate() error {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()
	if p.notificationFree != nil {
		p.notificationFree.Stop()
	}
	if p.mutedChannel != nil {
		p.mutedChannel.Stop()
	}
	p.mu.Lock()
	p.botID = ""
	p.notificationFree = nil
	p.mutedChannel = nil
	p.mu.Unlock()
	return nil
}

func (p *Plugin) UserHasBeenCreated(_ *plugin.Context, user *model.User) {
	p.handleNewUserNotifications(user)
}

func (p *Plugin) UserHasJoinedChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if member != nil {
		for _, feature := range p.features() {
			feature.MemberJoined(member.ChannelId, member.UserId)
		}
	}
}

func (p *Plugin) UserHasLeftChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if member != nil {
		for _, feature := range p.features() {
			feature.MemberLeft(member.ChannelId, member.UserId)
		}
	}
}

func (p *Plugin) features() []*channelselector.Feature {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var features []*channelselector.Feature
	if p.notificationFree != nil {
		features = append(features, p.notificationFree)
	}
	if p.mutedChannel != nil {
		features = append(features, p.mutedChannel)
	}
	return features
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	if dashboard.ServeStatus(w, r, p.API, p.dashboardStatus) {
		return
	}
	p.mu.RLock()
	var feature *channelselector.Feature
	switch r.URL.Path {
	case "/notification-free-channels":
		feature = p.notificationFree
	case "/muted-channels":
		feature = p.mutedChannel
	default:
		p.mu.RUnlock()
		http.NotFound(w, r)
		return
	}
	p.mu.RUnlock()
	if feature == nil {
		http.Error(w, "Channel settings are unavailable.", http.StatusServiceUnavailable)
		return
	}
	feature.ServeHTTP(w, r)
}

func main() {
	plugin.ClientMain(&Plugin{})
}
