package notificationfree

import (
	"fmt"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type Config struct {
	Enabled           bool
	IncludeTownSquare bool
	ErrorChannelID    string
	AuditChannelID    string
	AuditLevel        string
}

type Feature struct {
	api            plugin.API
	configLock     sync.RWMutex
	config         Config
	botID          string
	reportingBotID string
	reporter       reporting.Reporter
	worker         *worker.Group
	wake           chan struct{}
	eventLock      sync.Mutex
	lastEvent      int64
}

func New(api plugin.API, config Config, selectorBotID, reportingBotID string) *Feature {
	return &Feature{api: api, config: config, botID: selectorBotID, reportingBotID: reportingBotID}
}

func (p *Feature) Configure(config Config) {
	p.configLock.Lock()
	p.config = config
	p.configLock.Unlock()
	p.signal()
}

func (p *Feature) getConfiguration() Config {
	p.configLock.RLock()
	defer p.configLock.RUnlock()
	return p.config
}

func (p *Feature) Start() error {
	return p.startWorker()
}

func (p *Feature) Stop() {
	if p.worker != nil {
		p.worker.Stop()
	}
}

func (p *Feature) MembershipChanged() {
	p.signal()
}

func (p *Feature) signal() {
	p.configLock.RLock()
	wake := p.wake
	p.configLock.RUnlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func (p *Feature) reportError(message string, fields ...any) {
	p.reporter.Error(p.api, p.reportingBotID, p.getConfiguration().ErrorChannelID, message, fields...)
}

func (p *Feature) auditChannelTransition(channel *model.Channel, admin bool) {
	config := p.getConfiguration()
	if !config.Enabled || (channel.Name == model.DefaultChannelName && !config.IncludeTownSquare) ||
		!reporting.AuditLevelEnabled(config.AuditLevel) || config.AuditChannelID == "" {
		return
	}
	action := "became"
	if !admin {
		action = "is no longer"
	}
	message := fmt.Sprintf("Channel `%s` %s notification-free; member notification updates may still be pending.", channel.Id, action)
	if err := reporting.Audit(p.api, p.reportingBotID, config.AuditChannelID, message); err != nil {
		p.reportError("Could not write notification-free audit", "channel_id", channel.Id, "error", err)
	}
}
