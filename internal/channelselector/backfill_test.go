package channelselector

import (
	"testing"
	"time"
)

func TestFirstBackfillRetriesAfterRestart(t *testing.T) {
	p, api, _ := notificationFreeTestPlugin()
	api.members[0].SchemeAdmin = true
	api.fail = "alice"
	var roles map[string]bool
	var last time.Time
	p.runPass(&roles, &last)
	if api.values[indexKey] == nil || api.updateCalls["alice"] == 0 || api.updates["alice"] != nil {
		t.Fatalf("failed backfill was not recorded: updates %#v", api.updates)
	}
	api.fail = ""
	restarted := newTestFeature(api, p.config, p.botID, p.reportingBotID)
	if err := restarted.reconcile(); err != nil {
		t.Fatal(err)
	}
	if api.updates["alice"]["desktop"] != "mention" {
		t.Fatalf("backfill was not retried: %#v", api.updates)
	}
	calls := api.updateCalls["alice"]
	if err := restarted.reconcile(); err != nil {
		t.Fatal(err)
	}
	if api.updateCalls["alice"] != calls {
		t.Fatal("completed backfill was repeated")
	}
}

func TestBackfillDoesNotRepeatAfterIndexWriteFailure(t *testing.T) {
	p, api, _ := notificationFreeTestPlugin()
	api.members[0].SchemeAdmin = true
	api.failIndex = true
	var roles map[string]bool
	var last time.Time
	p.runPass(&roles, &last)
	if api.updateCalls["alice"] != 1 || api.values[indexKey] != nil {
		t.Fatalf("unexpected first pass: %d calls", api.updateCalls["alice"])
	}

	api.failIndex = false
	restarted := newTestFeature(api, p.config, p.botID, p.reportingBotID)
	roles = nil
	restarted.runPass(&roles, &last)
	if api.values[indexKey] == nil || api.updateCalls["alice"] != 1 {
		t.Fatalf("completed member update was repeated: %d calls", api.updateCalls["alice"])
	}
}

func TestFirstBackfillDoesNotAuditAnUnchangedRole(t *testing.T) {
	p, api, _ := notificationFreeTestPlugin()
	p.config.AuditChannelID = "audit"
	p.config.AuditLevel = "all"
	api.members[0].SchemeAdmin = true
	var roles map[string]bool
	var last time.Time
	p.runPass(&roles, &last)
	if len(api.posts) != 0 || api.updates["alice"]["desktop"] != "mention" {
		t.Fatalf("unexpected backfill audit or update: posts %#v updates %#v", api.posts, api.updates)
	}
}
