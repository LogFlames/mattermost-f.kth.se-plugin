package channelselector

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

func queuedEventCount(api *notificationFreeTestAPI) int {
	count := 0
	for key := range api.values {
		if strings.HasPrefix(key, eventPrefix) {
			count++
		}
	}
	return count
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

func TestNotificationFreeJoinBurstIsBatched(t *testing.T) {
	p, api, channel := adminBaseline(t)
	const joins = 250
	ids := addJoiningUsers(t, p, api, channel.Id, joins)
	if got := queuedEventCount(api); got != joins {
		t.Fatalf("queued %d events, want %d", got, joins)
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
	if want := (joins + membershipChunkSize - 1) / membershipChunkSize; api.stateSaves != want {
		t.Fatalf("channel state saved %d times, want %d", api.stateSaves, want)
	}
	if api.listings != 0 {
		t.Fatalf("incremental processing listed channel members %d times", api.listings)
	}
	if got := queuedEventCount(api); got != 0 {
		t.Fatalf("%d events remain queued", got)
	}
	state, err := p.loadState(channel.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Pending) != 0 || !state.Members[ids[0]] || !state.Members[ids[joins-1]] {
		t.Fatalf("unexpected state: %d pending, members %d", len(state.Pending), len(state.Members))
	}
}

func TestNotificationFreeJoinThenLeaveInBatch(t *testing.T) {
	p, api, channel := adminBaseline(t)
	api.users["bob"] = &model.User{Id: "bob"}
	p.MemberJoined(channel.Id, "bob")
	p.MemberLeft(channel.Id, "bob")
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 0 {
		t.Fatalf("member who left was updated: %#v", api.updates)
	}
	state, _ := p.loadState(channel.Id)
	if state.Members["bob"] || state.Pending["bob"] {
		t.Fatalf("departed member remains in state: %#v", state)
	}
}

func TestNotificationFreeJoinedMemberAlreadyLeft(t *testing.T) {
	p, api, channel := adminBaseline(t)
	api.users["bob"] = &model.User{Id: "bob"}
	api.leftUsers = map[string]bool{"bob": true}
	p.MemberJoined(channel.Id, "bob")
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if queuedEventCount(api) != 0 {
		t.Fatal("event for a departed member was not completed")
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
	if queuedEventCount(api) != 0 {
		t.Fatal("processed events were retained")
	}
	api.fail = ""
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if api.updates["user0"]["desktop"] != "mention" {
		t.Fatalf("failed update was not retried: %#v", api.updates)
	}
}

func TestNotificationFreeDisabledDiscardsQueueAndReconciles(t *testing.T) {
	p, api, channel := adminBaseline(t)
	addJoiningUsers(t, p, api, channel.Id, 2)
	p.config.Enabled = false
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	p.MemberJoined(channel.Id, "alice")
	if len(api.updates) != 0 || queuedEventCount(api) != 2 {
		t.Fatalf("disabled feature acted: %d updates, %d queued", len(api.updates), queuedEventCount(api))
	}
	p.discardEvents()
	if queuedEventCount(api) != 0 {
		t.Fatal("events not discarded while disabled")
	}
	p.config.Enabled = true
	if err := p.reconcileWithInitialRoles(nil); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 2 {
		t.Fatalf("reconcile did not cover discarded joins: %d updates", len(api.updates))
	}
}

func TestNotificationFreeNonAdminBotOnlyTracksLeaves(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}
	api.users["bob"] = &model.User{Id: "bob"}
	p.MemberJoined(channel.Id, "bob")
	p.MemberLeft(channel.Id, "alice")
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	state, _ := p.loadState(channel.Id)
	if len(api.updates) != 0 || state.Members["alice"] || state.Members["bob"] || queuedEventCount(api) != 0 {
		t.Fatalf("unexpected result: updates %#v state %#v", api.updates, state)
	}
}

func TestNotificationFreeRoleEventCoversQueuedJoins(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}
	api.values[indexKey] = []byte("{}")
	api.users["bob"] = &model.User{Id: "bob"}
	api.members = append(api.members, model.ChannelMember{UserId: "bob"})
	p.MemberJoined(channel.Id, "bob")
	api.members[0].SchemeAdmin = true
	if err := p.enqueue(queuedEvent{Kind: "role", ChannelID: channel.Id, Admin: true}); err != nil {
		t.Fatal(err)
	}
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 2 || api.updates["alice"] == nil || api.updates["bob"] == nil || queuedEventCount(api) != 0 {
		t.Fatalf("role transition updates: %#v", api.updates)
	}
}

func TestNotificationFreeRunPassBaselinesThenProcessesJoins(t *testing.T) {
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
	if api.updates["bob"]["desktop"] != "mention" || queuedEventCount(api) != 0 {
		t.Fatalf("join pass: updates %#v", api.updates)
	}
}

func TestNotificationFreeHookQueueing(t *testing.T) {
	p, api, channel := adminBaseline(t)
	p.config.Enabled = false
	p.MemberJoined(channel.Id, "bob")
	if queuedEventCount(api) != 0 {
		t.Fatal("disabled feature queued an event")
	}
	p.config.Enabled = true
	p.MemberJoined(channel.Id, p.botID)
	p.MemberLeft(channel.Id, p.botID)
	if queuedEventCount(api) != 0 || !p.reconcileNeeded.Load() {
		t.Fatal("selector membership should request reconciliation instead of queueing")
	}
	p.MemberJoined("", "bob")
	p.MemberJoined(channel.Id, "bob")
	if queuedEventCount(api) != 1 {
		t.Fatalf("expected one queued event, got %d", queuedEventCount(api))
	}
}
