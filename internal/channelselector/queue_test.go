package channelselector

import (
	"fmt"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

func dirtyChannelCount(p *Feature) int {
	p.dirtyLock.Lock()
	defer p.dirtyLock.Unlock()
	return len(p.dirtyChannels)
}

func addJoiningUsers(t *testing.T, p *Feature, api *notificationFreeTestAPI, channelID string, count int) []string {
	t.Helper()
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("user%d", i)
		api.users[ids[i]] = &model.User{Id: ids[i]}
		api.members = append(api.members, model.ChannelMember{UserId: ids[i]})
		p.MemberJoined(channelID, ids[i])
	}
	return ids
}

func adminBaseline(t *testing.T) (*Feature, *notificationFreeTestAPI, *model.Channel) {
	t.Helper()
	p, api, channel := notificationFreeTestPlugin()
	api.members[0].SchemeAdmin = true
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}
	api.values[indexKey] = []byte("{}")
	return p, api, channel
}

func TestNotificationFreeJoinBurstCoalescesByChannel(t *testing.T) {
	p, api, channel := adminBaseline(t)
	const joins = 250
	ids := addJoiningUsers(t, p, api, channel.Id, joins)
	if got := dirtyChannelCount(p); got != 1 {
		t.Fatalf("dirty channel count = %d, want 1 for %d events", got, joins)
	}
	api.stateSaves, api.listings = 0, 0
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if api.updates[id]["desktop"] != "mention" {
			t.Fatalf("member %s was not updated", id)
		}
	}
	if api.stateSaves != 2 {
		t.Fatalf("channel state saved %d times, want pending and completed snapshots", api.stateSaves)
	}
	if api.listings != 2 {
		t.Fatalf("listed channel member pages %d times, want two pages for %d members", api.listings, joins+3)
	}
	if dirtyChannelCount(p) != 0 {
		t.Fatal("processed channel remained dirty")
	}
	state, err := p.loadState(channel.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Pending) != 0 || !state.Members[ids[0]] || !state.Members[ids[joins-1]] {
		t.Fatalf("unexpected state: %d pending, members %d", len(state.Pending), len(state.Members))
	}
}

func TestNotificationFreeJoinThenLeaveCoalescesToCurrentState(t *testing.T) {
	p, api, channel := adminBaseline(t)
	api.users["bob"] = &model.User{Id: "bob"}
	p.MemberJoined(channel.Id, "bob")
	p.MemberLeft(channel.Id, "bob")
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 0 {
		t.Fatalf("departed member was updated: %#v", api.updates)
	}
	state, _ := p.loadState(channel.Id)
	if state.Members["bob"] || state.Pending["bob"] {
		t.Fatalf("departed member remains in state: %#v", state)
	}
}

func TestNotificationFreeFailedJoinRetriedByReconcile(t *testing.T) {
	p, api, channel := adminBaseline(t)
	addJoiningUsers(t, p, api, channel.Id, 2)
	api.fail = "user0"
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.updates["user0"]; ok || api.updates["user1"] == nil {
		t.Fatalf("unexpected updates: %#v", api.updates)
	}
	state, err := p.loadState(channel.Id)
	if err != nil || !state.Pending["user0"] {
		t.Fatalf("failed update was not retained for reconciliation: state=%+v err=%v", state, err)
	}
	api.fail = ""
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if api.updates["user0"]["desktop"] != "mention" {
		t.Fatalf("failed update was not retried: %#v", api.updates)
	}
}

func TestNotificationFreeDisabledDropsDirtyStateAndReconciles(t *testing.T) {
	p, api, channel := adminBaseline(t)
	addJoiningUsers(t, p, api, channel.Id, 2)
	p.config.Enabled = false
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	p.MemberJoined(channel.Id, "alice")
	if len(api.updates) != 0 || dirtyChannelCount(p) != 1 {
		t.Fatalf("disabled feature acted or lost existing dirty state: %d updates, %d dirty", len(api.updates), dirtyChannelCount(p))
	}
	p.discardEvents()
	if dirtyChannelCount(p) != 0 {
		t.Fatal("dirty state not discarded while disabled")
	}
	p.config.Enabled = true
	if err := p.reconcileWithInitialRoles(nil); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 2 {
		t.Fatalf("reconcile did not cover discarded joins: %d updates", len(api.updates))
	}
}

func TestNotificationFreeRoleEventMarksChannelDirty(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}
	api.members[0].SchemeAdmin = true
	api.members = append(api.members, model.ChannelMember{UserId: "bob"})
	api.users["bob"] = &model.User{Id: "bob"}
	p.markDirty(channel.Id)
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 2 || api.updates["alice"] == nil || api.updates["bob"] == nil {
		t.Fatalf("role transition updates: %#v", api.updates)
	}
}

func TestNotificationFreeRunPassReconcilesDirtyJoin(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	api.members[0].SchemeAdmin = true
	var roles map[string]bool
	var last time.Time
	p.runPass(&roles, &last)
	if api.values[indexKey] == nil || api.updates["alice"]["desktop"] != "mention" || roles != nil {
		t.Fatalf("baseline pass: index %q updates %#v", api.values[indexKey], api.updates)
	}
	api.members = append(api.members, model.ChannelMember{UserId: "bob"})
	p.MemberJoined(channel.Id, "bob")
	p.runPass(&roles, &last)
	if api.updates["bob"]["desktop"] != "mention" || dirtyChannelCount(p) != 0 {
		t.Fatalf("join pass: updates %#v", api.updates)
	}
}

func TestNotificationFreeHooksMarkOnlyEnabledChannelsDirty(t *testing.T) {
	p, _, channel := notificationFreeTestPlugin()
	p.config.Enabled = false
	p.MemberJoined(channel.Id, "bob")
	if dirtyChannelCount(p) != 0 {
		t.Fatal("disabled feature marked a channel dirty")
	}
	p.config.Enabled = true
	p.MemberJoined(channel.Id, p.botID)
	p.MemberLeft(channel.Id, p.botID)
	if dirtyChannelCount(p) != 0 || !p.reconcileNeeded.Load() {
		t.Fatal("selector membership should request full reconciliation")
	}
	p.MemberJoined("", "bob")
	p.MemberJoined(channel.Id, "bob")
	p.MemberLeft(channel.Id, "bob")
	if dirtyChannelCount(p) != 1 {
		t.Fatalf("repeated events were not coalesced: %d", dirtyChannelCount(p))
	}
}
