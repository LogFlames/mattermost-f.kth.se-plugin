package main

import (
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Plugin) EnsureBot() error {
	account, err := bot.EnsureSystemAdmin(p.API, model.Bot{
		Username:    "f.kth.se-channels-bot",
		DisplayName: "f.kth.se-plugin",
		Description: "Maintains default channel membership and sidebar categories.",
	})
	if err != nil {
		return err
	}
	p.pluginBot = *account
	return nil
}
