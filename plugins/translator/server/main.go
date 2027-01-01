package main

import (
	"fmt"
	"net/http"
	"slices"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mistral"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/translator/assets"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type configuration struct {
	TranslatorBot_OnOffBool               bool
	TranslatorBot_APIKey                  string
	TranslatorBot_MistralModel            mistral.ModelSettings
	TranslatorBot_SystemPrompt            string
	TranslatorBot_UserPrompt              string
	TranslatorBot_ErrorChannelID          string
	TranslatorBot_AuditChannelID          string
	TranslatorBot_AuditLevel              string
	TranslatorBot_Dictionary              string
	TranslatorBot_Custom_ChannelList      []translatorChannel
	TranslatorBot_Custom_ExcludedChannels []string
}

type Plugin struct {
	plugin.MattermostPlugin
	configurationLock sync.RWMutex
	configuration     *configuration
	modelAPIKey       string
	translatorBot     model.Bot
	reporter          reporting.Reporter
	configState       dashboard.ConfigState
}

func (p *Plugin) getConfiguration() *configuration {
	p.configurationLock.RLock()
	defer p.configurationLock.RUnlock()
	if p.configuration == nil {
		return &configuration{}
	}
	return p.configuration
}

func (p *Plugin) OnConfigurationChange() error {
	return p.configState.Record(p.loadConfiguration())
}

func (p *Plugin) loadConfiguration() error {
	config := &configuration{}
	if err := p.API.LoadPluginConfiguration(config); err != nil {
		return fmt.Errorf("load translator configuration: %w", err)
	}
	// The model list only needs the saved key, so it stays available while other settings are invalid.
	p.configurationLock.Lock()
	p.modelAPIKey = config.TranslatorBot_APIKey
	p.configurationLock.Unlock()
	if config.TranslatorBot_OnOffBool {
		if err := validateTranslatorConfiguration(config); err != nil {
			return err
		}
	}
	config.TranslatorBot_Custom_ChannelList = slices.Clone(config.TranslatorBot_Custom_ChannelList)
	for i := range config.TranslatorBot_Custom_ChannelList {
		channel := &config.TranslatorBot_Custom_ChannelList[i]
		channel.ChannelIDs = slices.Clone(channel.ChannelIDs)
		channel.AddToChannelIDs = slices.Clone(channel.AddToChannelIDs)
	}
	config.TranslatorBot_Custom_ExcludedChannels = slices.Clone(config.TranslatorBot_Custom_ExcludedChannels)
	p.configurationLock.Lock()
	p.configuration = config
	p.configurationLock.Unlock()
	return nil
}

func (p *Plugin) OnActivate() error {
	account, err := bot.EnsureAllowExisting(p.API, model.Bot{
		Username: "translator-bot", DisplayName: "Translator",
		Description: "Translates Mattermost messages into English",
	})
	if err != nil {
		return err
	}
	p.translatorBot = *account
	if account.OwnerId == p.API.GetPluginID() {
		if appErr := p.API.SetProfileImage(account.UserId, assets.TranslatorBotProfilePicture); appErr != nil {
			return fmt.Errorf("set translator bot profile image: %w", appErr)
		}
	}
	return nil
}

func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	if config := p.getConfiguration(); config.TranslatorBot_OnOffBool {
		p.translatorMessageHasBeenPosted(post)
	}
}

func (p *Plugin) ReactionHasBeenAdded(_ *plugin.Context, reaction *model.Reaction) {
	if config := p.getConfiguration(); config.TranslatorBot_OnOffBool {
		p.translatorReactionHasBeenAdded(reaction)
	}
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	if dashboard.ServeStatus(w, r, p.API, p.dashboardStatus) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/mistral/models" {
		http.NotFound(w, r)
		return
	}
	p.configurationLock.RLock()
	apiKey := p.modelAPIKey
	p.configurationLock.RUnlock()
	mistral.ServeModels(p.API, apiKey, w, r)
}

func main() {
	plugin.ClientMain(&Plugin{})
}
