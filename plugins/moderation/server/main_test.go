package main

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

func TestActivationCreatesModerationBotWithoutRenamingExistingBots(t *testing.T) {
	api := &threadConfigTestAPI{
		bots: map[string]*model.Bot{
			"f.kth.se-messages-bot": {
				UserId: "f.kth.se-messages-bot", OwnerId: "message-utilities", DisplayName: "f.kth.se-plugin",
			},
		},
	}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnActivate(); err != nil {
		t.Fatalf("activate moderation: %v", err)
	}
	defer p.OnDeactivate()

	moderationBot := api.bots["f.kth.se-moderation-bot"]
	if moderationBot == nil || moderationBot.OwnerId != api.GetPluginID() || moderationBot.DisplayName != "f.kth.se-plugin" {
		t.Fatalf("moderation bot was not created with its expected identity: %+v", moderationBot)
	}
	oldBot := api.bots["f.kth.se-messages-bot"]
	if oldBot.OwnerId != "message-utilities" || oldBot.DisplayName != "f.kth.se-plugin" {
		t.Fatalf("existing message utilities bot was changed: %+v", oldBot)
	}
	if len(api.commands) != 2 || api.commands[0] != "at-channel" || api.commands[1] != "thread" {
		t.Fatalf("moderation commands not registered: %v", api.commands)
	}
}
