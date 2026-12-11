package notificationfree

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

func TestNotificationFreeRapidRejoin(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	api.members[0].SchemeAdmin = true
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}
	leave := model.NewWebSocketEvent(model.WebsocketEventUserRemoved, "", channel.Id, "", nil, "")
	leave.Add("user_id", "alice")
	join := model.NewWebSocketEvent(model.WebsocketEventUserAdded, "", channel.Id, "", nil, "")
	join.Add("user_id", "alice")
	if err := p.recordEvent(leave, false); err != nil {
		t.Fatal(err)
	}
	if err := p.recordEvent(join, false); err != nil {
		t.Fatal(err)
	}
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 1 || api.updates["alice"]["desktop"] != "mention" {
		t.Fatalf("rejoin updates: %#v", api.updates)
	}
}
