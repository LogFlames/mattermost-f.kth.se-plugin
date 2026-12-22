package channelselector

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	indexKey      = "notification_free_channels"
	channelPrefix = "notification_free_channel_"
)

func testDefinition() Definition {
	return Definition{
		Name: "notification-free", IndexKey: indexKey, ChannelPrefix: channelPrefix,
		UpdateMember: func(api plugin.API, channelID, userID string, admin bool) *model.AppError {
			level := model.ChannelNotifyAll
			if admin {
				level = model.ChannelNotifyMention
			}
			_, err := api.UpdateChannelMemberNotifications(channelID, userID, map[string]string{
				model.DesktopNotifyProp: level, model.PushNotifyProp: level,
				model.DesktopThreadsNotifyProp: model.ChannelNotifyAll, model.PushThreadsNotifyProp: model.ChannelNotifyAll,
			})
			return err
		},
	}
}

func newTestFeature(api plugin.API, config Config, selectorBotID, reportingBotID string) *Feature {
	return New(api, config, selectorBotID, reportingBotID, testDefinition())
}

func TestStartRejectsIncompleteDefinition(t *testing.T) {
	definition := testDefinition()
	definition.UpdateMember = nil
	feature := New(&notificationFreeTestAPI{}, Config{Enabled: true}, "selector", "reporter", definition)
	if err := feature.Start(); err == nil || feature.worker != nil {
		t.Fatalf("incomplete definition started: err=%v", err)
	}
}
