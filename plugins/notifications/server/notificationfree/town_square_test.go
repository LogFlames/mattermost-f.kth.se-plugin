package notificationfree

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

func TestNotificationFreeEnablingTownSquareDoesNotBackfill(t *testing.T) {
	p, api, _ := notificationFreeTestPlugin()
	api.channelName = model.DefaultChannelName
	api.members[0].SchemeAdmin = true
	p.config.IncludeTownSquare = false
	if err := p.reconcile(); err != nil {
		t.Fatal(err)
	}
	p.config.IncludeTownSquare = true
	if err := p.reconcile(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 0 {
		t.Fatalf("enabling town-square backfilled existing members: %#v", api.updates)
	}
}
