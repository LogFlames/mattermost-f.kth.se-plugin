package channelselector

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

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

type Definition struct {
	Name          string
	IndexKey      string
	ChannelPrefix string
	UpdateMember  func(api plugin.API, channelID, userID string, admin bool) *model.AppError
}

type Feature struct {
	api            plugin.API
	configLock     sync.RWMutex
	config         Config
	botID          string
	reportingBotID string
	definition     Definition
	reporter       reporting.Reporter
	worker         *worker.Group
	wake           chan struct{}
	dirtyLock      sync.Mutex
	dirtyChannels  map[string]struct{}
	// batchDelay lets a burst of membership events accumulate before a pass.
	batchDelay      time.Duration
	baselined       atomic.Bool
	reconcileNeeded atomic.Bool
}

const defaultBatchDelay = 250 * time.Millisecond

func New(api plugin.API, config Config, selectorBotID, reportingBotID string, definition Definition) *Feature {
	return &Feature{
		api: api, config: config, botID: selectorBotID, reportingBotID: reportingBotID,
		batchDelay: defaultBatchDelay, definition: definition,
	}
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
	d := p.definition
	if p.api == nil || p.botID == "" || d.Name == "" || d.IndexKey == "" || d.ChannelPrefix == "" || d.UpdateMember == nil {
		return fmt.Errorf("channel selector %q is incompletely configured", d.Name)
	}
	return p.startWorker()
}

func (p *Feature) Stop() {
	if p.worker != nil {
		p.worker.Stop()
	}
}

// MemberJoined and MemberLeft mark the affected channel for reconciliation.
func (p *Feature) MemberJoined(channelID, userID string) {
	p.memberChanged("join", channelID, userID)
}

func (p *Feature) MemberLeft(channelID, userID string) {
	p.memberChanged("leave", channelID, userID)
}

func (p *Feature) memberChanged(kind, channelID, userID string) {
	if !p.getConfiguration().Enabled || channelID == "" || userID == "" {
		return
	}
	if userID == p.botID {
		// The selector bot's own membership changes which channels are eligible.
		p.reconcileNeeded.Store(true)
		p.signal()
		return
	}
	if err := p.recordMembership(kind, channelID, userID); err != nil {
		p.reportError("Could not record "+p.definition.Name+" membership change", "channel_id", channelID, "user_id", userID, "error", err)
	}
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
	message := fmt.Sprintf("Channel `%s` %s %s; member notification updates may still be pending.", channel.Id, action, p.definition.Name)
	if err := reporting.Audit(p.api, p.reportingBotID, config.AuditChannelID, message); err != nil {
		p.reportError("Could not write "+p.definition.Name+" audit", "channel_id", channel.Id, "error", err)
	}
}
