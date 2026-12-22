package channelselector

import (
	"testing"
)

func TestNotificationFreeRapidRejoinUsesCurrentMembership(t *testing.T) {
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
	state, err := p.loadState(channel.Id)
	if err != nil || !state.Members["alice"] || len(api.updates) != 0 {
		t.Fatalf("reconciled current membership: state=%+v updates=%#v err=%v", state, api.updates, err)
	}
}
