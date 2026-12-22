package channelselector

import (
	"encoding/json"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

func TestNotificationFreeRoleEvent(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}

	api.members[0].SchemeAdmin = true
	api.members[0].ChannelId = channel.Id
	memberJSON, err := json.Marshal(api.members[0])
	if err != nil {
		t.Fatal(err)
	}
	event := model.NewWebSocketEvent(model.WebsocketEventChannelMemberUpdated, "", "", p.botID, nil, "")
	event.Add("channelMember", string(memberJSON))
	if err := p.recordEvent(event); err != nil {
		t.Fatal(err)
	}
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 1 || api.updates["alice"]["desktop"] != "mention" {
		t.Fatalf("admin event updates: %#v", api.updates)
	}
	api.updates = make(map[string]map[string]string)
	if err := p.recordEvent(event); err != nil {
		t.Fatal(err)
	}
	api.members[0].SchemeAdmin = false
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 1 || api.updates["alice"]["desktop"] != "all" {
		t.Fatalf("reconciliation did not converge to the current role: %#v", api.updates)
	}
}

func TestNotificationFreeRoleChangeDuringInitialBaseline(t *testing.T) {
	p, api, _ := notificationFreeTestPlugin()
	roles, err := p.initialRoles()
	if err != nil {
		t.Fatal(err)
	}
	api.members[0].SchemeAdmin = true
	if err := p.reconcileWithInitialRoles(roles); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 1 || api.updates["alice"]["desktop"] != "mention" {
		t.Fatalf("initial role transition updates: %#v", api.updates)
	}
}
