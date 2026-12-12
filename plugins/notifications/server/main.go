package main

import (
	"fmt"
	"net/http"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/notifications/server/notificationfree"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	NotificationFreeEnabled           bool
	NotificationFreeIncludeTownSquare bool
	NewUserNotificationsEnabled       bool
	ErrorChannelID                    string
	AuditChannelID                    string
	AuditLevel                        string
}

func (c configuration) notificationFree() notificationfree.Config {
	return notificationfree.Config{
		Enabled: c.NotificationFreeEnabled, IncludeTownSquare: c.NotificationFreeIncludeTownSquare,
		ErrorChannelID: c.ErrorChannelID, AuditChannelID: c.AuditChannelID, AuditLevel: c.AuditLevel,
	}
}

type Plugin struct {
	plugin.MattermostPlugin
	lifecycleMu      sync.Mutex
	mu               sync.RWMutex
	config           configuration
	botID            string
	notificationFree *notificationfree.Feature
	reporter         reporting.Reporter
}

func (p *Plugin) OnConfigurationChange() error {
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
	p.mu.Lock()
	p.botID = account.UserId
	p.notificationFree = notificationfree.New(p.API, p.config.notificationFree(), selector.UserId, p.botID)
	p.mu.Unlock()
	if err := p.notificationFree.Start(); err != nil {
		p.mu.Lock()
		p.botID = ""
		p.notificationFree = nil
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
	p.mu.Lock()
	p.botID = ""
	p.notificationFree = nil
	p.mu.Unlock()
	return nil
}

func (p *Plugin) UserHasBeenCreated(_ *plugin.Context, user *model.User) {
	p.handleNewUserNotifications(user)
}

func (p *Plugin) UserHasJoinedChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if feature := p.feature(); feature != nil && member != nil {
		feature.MemberJoined(member.ChannelId, member.UserId)
	}
}

func (p *Plugin) UserHasLeftChannel(_ *plugin.Context, member *model.ChannelMember, _ *model.User) {
	if feature := p.feature(); feature != nil && member != nil {
		feature.MemberLeft(member.ChannelId, member.UserId)
	}
}

func (p *Plugin) feature() *notificationfree.Feature {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.notificationFree
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/notification-free-channels" {
		http.NotFound(w, r)
		return
	}
	p.mu.RLock()
	notificationFree := p.notificationFree
	p.mu.RUnlock()
	if notificationFree == nil {
		http.Error(w, "Notification-free channels are unavailable.", http.StatusServiceUnavailable)
		return
	}
	notificationFree.ServeHTTP(w, r)
}

func main() {
	plugin.ClientMain(&Plugin{})
}
