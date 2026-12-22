package main

import (
	"hash/fnv"
	"net/http"
	"sync"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/channelselector"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

func (p *Plugin) notificationFreeDefinition() channelselector.Definition {
	return channelselector.Definition{
		Name: "notification-free", IndexKey: "notification_free_channels",
		ChannelPrefix: "notification_free_channel_",
		UpdateMember: func(api plugin.API, channelID, userID string, admin bool) *model.AppError {
			level := model.ChannelNotifyAll
			if admin {
				level = model.ChannelNotifyMention
			}
			return p.updateChannelNotifications(api, channelID, userID, map[string]string{
				model.DesktopNotifyProp: level, model.PushNotifyProp: level,
				model.DesktopThreadsNotifyProp: model.ChannelNotifyAll, model.PushThreadsNotifyProp: model.ChannelNotifyAll,
			}, func(config configuration) bool { return config.NotificationFreeEnabled })
		},
	}
}

func (p *Plugin) mutedChannelDefinition() channelselector.Definition {
	return channelselector.Definition{
		Name: "muted", IndexKey: "muted_channel_channels",
		ChannelPrefix: "muted_channel_channel_",
		UpdateMember: func(api plugin.API, channelID, userID string, admin bool) *model.AppError {
			level := model.ChannelMarkUnreadAll
			if admin {
				level = model.ChannelMarkUnreadMention
			}
			return p.updateChannelNotifications(api, channelID, userID, map[string]string{model.MarkUnreadNotifyProp: level},
				func(config configuration) bool { return config.MutedChannelEnabled })
		},
	}
}

func (p *Plugin) updateChannelNotifications(api plugin.API, channelID, userID string, changes map[string]string, enabled func(configuration) bool) *model.AppError {
	lock := p.notificationLock(channelID, userID)
	lock.Lock()
	defer lock.Unlock()
	p.mu.RLock()
	config := p.config
	p.mu.RUnlock()
	if !enabled(config) {
		return model.NewAppError("updateChannelNotifications", "channel handling disabled", nil, "", http.StatusServiceUnavailable)
	}
	member, err := api.GetChannelMember(channelID, userID)
	if err != nil {
		return err
	}
	if member == nil {
		return model.NewAppError("updateChannelNotifications", "channel member lookup returned no member", nil, "", http.StatusNotFound)
	}
	props := make(map[string]string, len(member.NotifyProps)+len(changes))
	for key, value := range member.NotifyProps {
		props[key] = value
	}
	for key, value := range changes {
		props[key] = value
	}
	_, err = api.UpdateChannelMemberNotifications(channelID, userID, props)
	return err
}

// Serialize read-modify-write notification updates for one member while allowing
// independent channel members to proceed without a global API-call lock.
func (p *Plugin) notificationLock(channelID, userID string) *sync.Mutex {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(channelID + "\x00" + userID))
	return &p.notificationLocks[hash.Sum32()%uint32(len(p.notificationLocks))]
}
