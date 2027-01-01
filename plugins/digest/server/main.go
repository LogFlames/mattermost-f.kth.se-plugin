package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mistral"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

type configuration struct {
	Enabled           bool
	SourceChannelsSV  []string
	SourceChannelsEN  []string
	CurrentChannel    string
	DailySV           string
	DailyEN           string
	DailyTime         string
	DailySendEmpty    bool
	WeeklySV          string
	WeeklyEN          string
	WeeklyDay         string
	WeeklyTime        string
	WeeklySendEmpty   bool
	LeadTimeMinutes   string
	SlotGraceMinutes  string
	DailyInitialHours string
	DailyMaxAgeHours  string
	WeeklyInitialDays string
	WeeklyMaxAgeDays  string
	MaxPromptBytes    string
	APIKey            string
	Model             mistral.ModelSettings
	SystemPrompt      string
	Dictionary        string
	UserPrompt        string
	ErrorChannelID    string
	AuditChannelID    string
	AuditLevel        string
}

type Plugin struct {
	plugin.MattermostPlugin
	mu           sync.RWMutex
	config       configuration
	apiKey       string
	botID        string
	swedishBotID string
	englishBotID string
	workers      *worker.Group
	wake         chan struct{}
	reporter     reporting.Reporter
	configState  dashboard.ConfigState
	digestLock   interface {
		LockWithContext(context.Context) error
		Unlock()
	}
}

func (p *Plugin) publicationBots() (string, string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.swedishBotID, p.englishBotID
}

func (p *Plugin) snapshot() (configuration, string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.config, p.botID
}

func (p *Plugin) OnConfigurationChange() error {
	return p.configState.Record(p.loadConfiguration())
}

func (p *Plugin) loadConfiguration() error {
	var config configuration
	if err := p.API.LoadPluginConfiguration(&config); err != nil {
		return fmt.Errorf("load digest configuration: %w", err)
	}
	config.SourceChannelsSV = slices.Clone(config.SourceChannelsSV)
	config.SourceChannelsEN = slices.Clone(config.SourceChannelsEN)
	// The model list only needs the saved key, so it stays available while other settings are invalid.
	p.mu.Lock()
	p.apiKey = config.APIKey
	p.mu.Unlock()
	if config.Enabled {
		if err := p.validateConfiguration(config); err != nil {
			return err
		}
	}
	p.mu.Lock()
	p.config = config
	wake := p.wake
	p.mu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	return nil
}

func (p *Plugin) validateConfiguration(config configuration) error {
	if config.CurrentChannel == "" ||
		strings.TrimSpace(config.APIKey) == "" || strings.TrimSpace(config.Model.ID) == "" ||
		strings.TrimSpace(config.SystemPrompt) == "" || strings.TrimSpace(config.UserPrompt) == "" {
		return fmt.Errorf("digest sources, current-information channel, Mistral credentials, model and prompts are required")
	}
	sourceChannels := map[string][]string{"sv": config.SourceChannelsSV, "en": config.SourceChannelsEN}
	configuredLanguages := map[string]bool{
		"sv": config.DailySV != "" || config.WeeklySV != "",
		"en": config.DailyEN != "" || config.WeeklyEN != "",
	}
	if _, _, err := parseDigestTime(config.DailyTime, defaultDailyDigestTime); err != nil {
		return fmt.Errorf("invalid daily digest time: %w", err)
	}
	if _, _, err := parseDigestTime(config.WeeklyTime, defaultWeeklyDigestTime); err != nil {
		return fmt.Errorf("invalid weekly digest time: %w", err)
	}
	if _, err := parseDigestTiming(config); err != nil {
		return err
	}
	if _, err := parseBoundedInt(config.MaxPromptBytes, defaultMaxPromptBytes, 1000, 1000000); err != nil {
		return fmt.Errorf("invalid maximum prompt size: %w", err)
	}
	if _, err := parseDigestWeekday(config.WeeklyDay); err != nil {
		return fmt.Errorf("invalid weekly digest day: %w", err)
	}
	seenSources := map[string]bool{}
	for language, channels := range sourceChannels {
		if configuredLanguages[language] && len(channels) == 0 {
			return fmt.Errorf("%s digest source channels are required when a destination is configured", language)
		}
		seenLanguage := map[string]bool{}
		for _, id := range channels {
			if id == "" || seenLanguage[id] {
				return fmt.Errorf("%s digest source channels must be distinct and nonempty", language)
			}
			seenLanguage[id] = true
			seenSources[id] = true
			if _, err := publicSource(p.API, id); err != nil {
				return err
			}
		}
	}
	current, appErr := p.API.GetChannel(config.CurrentChannel)
	if appErr != nil {
		return fmt.Errorf("load current-information channel: %w", appErr)
	}
	if current == nil || current.Type != model.ChannelTypePrivate || current.DeleteAt != 0 || seenSources[current.Id] {
		return fmt.Errorf("current-information channel must be a separate active private channel")
	}
	seen := make(map[string]bool, len(seenSources)+1)
	for id := range seenSources {
		seen[id] = true
	}
	seen[config.CurrentChannel] = true
	for _, id := range []string{config.DailySV, config.DailyEN, config.WeeklySV, config.WeeklyEN} {
		if id == "" {
			continue
		}
		if seen[id] {
			return fmt.Errorf("configured digest destination channels must be distinct from each other and the sources")
		}
		channel, err := p.API.GetChannel(id)
		if err != nil {
			return fmt.Errorf("load digest destination %s: %w", id, err)
		}
		if channel == nil || channel.DeleteAt != 0 || channel.TeamId == "" ||
			(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
			return fmt.Errorf("digest destination %s must be an active team channel", id)
		}
		seen[id] = true
	}
	return nil
}

func (p *Plugin) OnActivate() error {
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-digest-bot", DisplayName: "f.kth.se-plugin",
		Description: "Reports Dagblad plugin errors and audit events.",
	})
	if err != nil {
		return err
	}
	swedishBot, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-dagblad-bot", DisplayName: "Fysiksektionens Dagblad",
		Description: "Sammanfattar aktuella nyheter, påminnelser och meddelanden från Fysiksektionen.",
	})
	if err != nil {
		return err
	}
	englishBot, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-dagblad-en-bot", DisplayName: "Physics Chapter News",
		Description: "Summarizes current news, reminders, and announcements from the Physics Chapter.",
	})
	if err != nil {
		return err
	}
	lock, err := cluster.NewMutex(p.API, "digest_worker")
	if err != nil {
		return fmt.Errorf("create digest worker lock: %w", err)
	}
	p.mu.Lock()
	p.botID = account.UserId
	p.swedishBotID = swedishBot.UserId
	p.englishBotID = englishBot.UserId
	p.wake = make(chan struct{}, 1)
	wake := p.wake
	p.digestLock = lock
	p.mu.Unlock()
	p.workers = worker.Start(context.Background(), func(ctx context.Context) {
		for {
			if err := lock.LockWithContext(ctx); err != nil {
				return
			}
			p.runDue(ctx)
			lock.Unlock()
			if _, ok := worker.Wait(ctx, wake, time.Minute); !ok {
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
	p.mu.Lock()
	p.botID = ""
	p.swedishBotID = ""
	p.englishBotID = ""
	p.wake = nil
	p.mu.Unlock()
	return nil
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	if dashboard.ServeStatus(w, r, p.API, p.dashboardStatus) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasPrefix(r.URL.Path, "/admin/") {
		p.serveAdmin(w, r)
		return
	}
	if r.URL.Path != "/mistral/models" {
		http.NotFound(w, r)
		return
	}
	p.mu.RLock()
	apiKey := p.apiKey
	p.mu.RUnlock()
	mistral.ServeModels(p.API, apiKey, w, r)
}

func (p *Plugin) report(operation string, err error, fields ...any) {
	config, botID := p.snapshot()
	fields = append(fields, "error", err)
	p.reporter.Error(p.API, botID, config.ErrorChannelID, operation, fields...)
}

func main() {
	plugin.ClientMain(&Plugin{})
}
