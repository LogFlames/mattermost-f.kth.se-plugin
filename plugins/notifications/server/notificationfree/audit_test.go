package notificationfree

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

func TestAuditChannelTransitionsOnly(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	p.config.AuditChannelID = "audit"
	p.config.AuditLevel = "all"
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}
	api.members[0].SchemeAdmin = true
	api.fail = "alice"
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 1 || api.posts[0].ChannelId != "audit" || api.posts[0].UserId != p.reportingBotID ||
		!strings.Contains(api.posts[0].Message, channel.Id) || !strings.Contains(api.posts[0].Message, "became") ||
		!strings.Contains(api.posts[0].Message, "pending") {
		t.Fatalf("admin gain audit: %#v", api.posts)
	}
	api.fail = ""
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	api.members = append(api.members, model.ChannelMember{UserId: "bob"})
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 1 {
		t.Fatalf("member update produced audit: %#v", api.posts)
	}
	api.members[0].SchemeAdmin = false
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 2 || !strings.Contains(api.posts[1].Message, channel.Id) ||
		!strings.Contains(api.posts[1].Message, "no longer") {
		t.Fatalf("admin loss audit: %#v", api.posts)
	}
}

func TestAuditDisabledAndFailureReporting(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	p.config.AuditChannelID = "audit"
	p.config.ErrorChannelID = "errors"
	p.config.AuditLevel = "none"
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}

	api.members[0].SchemeAdmin = true
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 0 {
		t.Fatalf("disabled audit posted: %#v", api.posts)
	}
	p.config.AuditLevel = "all"
	p.config.Enabled = false
	api.members[0].SchemeAdmin = false
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 0 {
		t.Fatalf("disabled feature posted: %#v", api.posts)
	}
	p.config.Enabled = true
	api.auditErr = &model.AppError{StatusCode: http.StatusInternalServerError, DetailedError: "private diagnostic"}
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 1 || api.posts[0].ChannelId != "errors" || api.posts[0].UserId != p.reportingBotID ||
		!strings.Contains(api.posts[0].Message, channel.Id) ||
		!strings.Contains(api.posts[0].Message, "HTTP 500") ||
		strings.Contains(api.posts[0].Message, "private diagnostic") || len(api.logs) == 0 {
		t.Fatalf("audit error reporting: posts=%#v logs=%#v", api.posts, api.logs)
	}
	if api.updates["alice"]["desktop"] != "all" {
		t.Fatalf("audit failure prevented notification update: %#v", api.updates)
	}
}

func TestNotificationFreeErrorsUseReportingBot(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	p.config.ErrorChannelID = "errors"
	p.reportError("Could not reconcile notification-free channel", "channel_id", channel.Id)
	if len(api.posts) != 1 || api.posts[0].UserId != "reporter" ||
		api.posts[0].ChannelId != "errors" || !strings.Contains(api.posts[0].Message, channel.Id) {
		t.Fatalf("error report: %#v", api.posts)
	}
}
