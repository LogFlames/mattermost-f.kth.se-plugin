package channelselector

import (
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	indexKey      = "notification_free_channels"
	channelPrefix = "notification_free_channel_"
	eventPrefix   = "notification_free_event_"
)

func testDefinition() Definition {
	return Definition{
		Name: "notification-free", IndexKey: indexKey, ChannelPrefix: channelPrefix, EventPrefix: eventPrefix,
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
