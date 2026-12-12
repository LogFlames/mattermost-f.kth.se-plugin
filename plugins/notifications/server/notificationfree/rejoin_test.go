package notificationfree

import (
	"testing"
)

func TestNotificationFreeRapidRejoin(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	api.members[0].SchemeAdmin = true
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}
	if err := p.recordMembership("leave", channel.Id, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := p.recordMembership("join", channel.Id, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 1 || api.updates["alice"]["desktop"] != "mention" {
		t.Fatalf("rejoin updates: %#v", api.updates)
	}
}
