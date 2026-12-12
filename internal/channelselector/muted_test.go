package channelselector

import (
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

func TestIndependentMutedSelectorBackfillJoinsAndTransitions(t *testing.T) {
	free, api, channel := notificationFreeTestPlugin()
	api.members[0].SchemeAdmin = true
	definition := Definition{
		Name: "muted", IndexKey: "muted_index", ChannelPrefix: "muted_channel_", EventPrefix: "muted_event_",
		UpdateMember: func(api plugin.API, channelID, userID string, admin bool) *model.AppError {
			level := model.ChannelMarkUnreadAll
			if admin {
				level = model.ChannelMarkUnreadMention
			}
			_, err := api.UpdateChannelMemberNotifications(channelID, userID, map[string]string{model.MarkUnreadNotifyProp: level})
			return err
		},
	}
	muted := New(api, free.config, free.botID, free.reportingBotID, definition)
	var roles map[string]bool
	var last time.Time
	muted.runPass(&roles, &last)
	if api.updates["alice"][model.MarkUnreadNotifyProp] != model.ChannelMarkUnreadMention || api.updates["another-bot"] != nil {
		t.Fatalf("backfill did not mute only human members: %#v", api.updates)
	}
	if api.values[indexKey] != nil || api.values[definition.IndexKey] == nil {
		t.Fatal("selector indexes are not independent")
	}
	api.members = append(api.members, model.ChannelMember{UserId: "bob"})
	muted.MemberJoined(channel.Id, "bob")
	if err := muted.processEvents(); err != nil {
		t.Fatal(err)
	}
	if api.updates["bob"][model.MarkUnreadNotifyProp] != model.ChannelMarkUnreadMention {
		t.Fatalf("join did not mute member: %#v", api.updates)
	}
	api.members[0].SchemeAdmin = false
	if err := muted.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alice", "bob"} {
		if api.updates[id][model.MarkUnreadNotifyProp] != model.ChannelMarkUnreadAll {
			t.Fatalf("admin loss did not unmute %s: %#v", id, api.updates)
		}
	}
	muted.config.Enabled = false
	api.members[0].SchemeAdmin = true
	if err := muted.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if api.updates["alice"][model.MarkUnreadNotifyProp] != model.ChannelMarkUnreadAll {
		t.Fatal("disabled feature changed preferences")
	}
}
