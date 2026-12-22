package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
)

func internationalPreviewKinds(t *testing.T, preview dashboard.Preview) []string {
	t.Helper()
	kinds := []string{}
	for _, change := range preview.Changes {
		if change.UserID != "student" {
			t.Fatalf("change for an unreviewed user: %+v", change)
		}
		kinds = append(kinds, change.Kind)
	}
	slices.Sort(kinds)
	return kinds
}

func requestInternationalPreview(t *testing.T, p *Plugin, username string) dashboard.Preview {
	t.Helper()
	w := dashboardCall(t, p, "admin", "preview", dashboard.Input{Action: internationalOnboardingAction, Username: username})
	var preview dashboard.Preview
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	return preview
}

func TestInternationalDashboardPreviewsAndRerunsAllSteps(t *testing.T) {
	p, api := newInternationalTestPlugin(t, nil)
	international, status := true, 0
	keycloakInternationalServer(t, &international, &status)

	first := requestInternationalPreview(t, p, "student")
	if got := internationalPreviewKinds(t, first); !slices.Equal(got, []string{"add_channel", "add_team", "add_team", "rerun", "track"}) || api.mutations != 0 || api.placements != 0 {
		t.Fatalf("unexpected first preview: %v mutations=%d", got, api.mutations)
	}
	w := dashboardCall(t, p, "admin", "execute", map[string]string{"preview_id": first.ID})
	var result map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result["status"] != "succeeded" || result["failed"] != float64(0) || result["user_id"] != "student" {
		t.Fatalf("execute: %d %s", w.Code, w.Body)
	}
	api.assertOnboarded(t)
	if audits := api.posts("audit"); len(audits) != 1 || !strings.Contains(audits[0], internationalOnboardingAction) || !strings.Contains(audits[0], `"actor":"admin"`) || !strings.Contains(audits[0], `"status":"succeeded"`) {
		t.Fatalf("dashboard re-run not audited: %v", audits)
	}

	// A re-run is idempotent apart from re-queued category placement and lost mutes.
	api.channelMembers[testSwedishDefault+"/student"].NotifyProps = model.GetDefaultChannelNotifyProps()
	second := requestInternationalPreview(t, p, "@student")
	if got := internationalPreviewKinds(t, second); !slices.Equal(got, []string{"category", "mute", "rerun"}) {
		t.Fatalf("unexpected second preview: %v", got)
	}
	mutations, placements := api.mutations, api.placements
	if w = dashboardCall(t, p, "admin", "execute", map[string]string{"preview_id": second.ID}); w.Code != http.StatusOK {
		t.Fatalf("second execute: %d %s", w.Code, w.Body)
	}
	api.assertOnboarded(t)
	if api.placements != placements+1 || api.mutations != mutations+1 {
		t.Fatalf("unexpected re-run changes: mutations %d -> %d, placements %d -> %d", mutations, api.mutations, placements, api.placements)
	}
}

func TestInternationalDashboardRerunsTrackedUserWithoutDetectableChanges(t *testing.T) {
	p, api := newInternationalTestPlugin(t, map[string]any{
		"internationalstudents_defaultchannels": []any{},
		"internationalstudents_users":           []any{"student"},
	})
	international, status := true, 0
	keycloakInternationalServer(t, &international, &status)
	api.teamMembers[testEnglishTeam+"/student"] = true
	api.teamMembers[testSwedishTeam+"/student"] = true
	mutedProps := model.GetDefaultChannelNotifyProps()
	mutedProps[model.MarkUnreadNotifyProp] = model.ChannelMarkUnreadMention
	api.channelMembers[testTownSquare+"/student"] = &model.ChannelMember{ChannelId: testTownSquare, UserId: "student", NotifyProps: mutedProps}
	api.channelMembers[testEnglishAllowlist+"/student"] = &model.ChannelMember{ChannelId: testEnglishAllowlist, UserId: "student", NotifyProps: model.GetDefaultChannelNotifyProps()}
	execute := func(preview dashboard.Preview) map[string]any {
		t.Helper()
		w := dashboardCall(t, p, "admin", "execute", map[string]string{"preview_id": preview.ID})
		var result map[string]any
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("execute: %d %s", w.Code, w.Body)
		}
		return result
	}

	// A default channel membership is still pending, so muting cannot finish yet.
	pending := requestInternationalPreview(t, p, "student")
	if got := internationalPreviewKinds(t, pending); !slices.Equal(got, []string{"mute_pending", "rerun"}) {
		t.Fatalf("unexpected pending preview: %v", got)
	}
	if result := execute(pending); result["status"] != "partial" || result["failed"] != float64(1) || result["completed"] != float64(3) {
		t.Fatalf("pending membership re-run: %v", result)
	}
	if errorsPosted := api.posts("errors"); len(errorsPosted) != 1 || !strings.Contains(errorsPosted[0], "partial") {
		t.Fatalf("pending muting not reported: %v", errorsPosted)
	}

	// With nothing detectable left, the reviewed re-run still runs every step.
	api.channelMembers[testSwedishDefault+"/student"] = &model.ChannelMember{ChannelId: testSwedishDefault, UserId: "student", NotifyProps: mutedProps}
	current := requestInternationalPreview(t, p, "student")
	if got := internationalPreviewKinds(t, current); !slices.Equal(got, []string{"rerun"}) {
		t.Fatalf("unexpected up-to-date preview: %v", got)
	}
	if result := execute(current); result["status"] != "succeeded" || result["failed"] != float64(0) || result["completed"] != float64(4) || result["user_id"] != "student" {
		t.Fatalf("up-to-date re-run: %v", result)
	}
	audits := api.posts("audit")
	if len(audits) != 2 || !strings.Contains(audits[0], `"status":"partial"`) || !strings.Contains(audits[1], `"status":"succeeded"`) {
		t.Fatalf("re-runs not audited: %v", audits)
	}
	if a := api.muted; !a(testTownSquare) || !a(testSwedishDefault) || a(testEnglishAllowlist) {
		t.Fatal("muting changed unexpectedly")
	}
}

func TestInternationalDashboardRejectsChangedStateAndReportsPartialFailure(t *testing.T) {
	p, api := newInternationalTestPlugin(t, nil)
	international, status := true, 0
	keycloakInternationalServer(t, &international, &status)

	stale := requestInternationalPreview(t, p, "student")
	api.teamMembers[testEnglishTeam+"/student"] = true
	if w := dashboardCall(t, p, "admin", "execute", map[string]string{"preview_id": stale.ID}); w.Code != http.StatusConflict || api.mutations != 0 {
		t.Fatalf("changed state was applied: %d", w.Code)
	}

	api.failMute = true
	preview := requestInternationalPreview(t, p, "student")
	w := dashboardCall(t, p, "admin", "execute", map[string]string{"preview_id": preview.ID})
	var result map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result["status"] != "partial" || result["failed"] != float64(1) {
		t.Fatalf("partial execute: %d %s", w.Code, w.Body)
	}
	if errorsPosted := api.posts("errors"); len(errorsPosted) != 1 || !strings.Contains(errorsPosted[0], "partial") || !strings.Contains(errorsPosted[0], "`student`") {
		t.Fatalf("partial outcome not reported: %v", errorsPosted)
	}
}

func TestInternationalDashboardKeycloakOutcomesHaveNoSideEffects(t *testing.T) {
	p, api := newInternationalTestPlugin(t, nil)
	international, status := false, 0
	keycloakInternationalServer(t, &international, &status)

	preview := requestInternationalPreview(t, p, "student")
	if len(preview.Changes) != 0 || !strings.Contains(preview.Summary, "not an international") {
		t.Fatalf("unexpected not-international preview: %+v", preview)
	}
	if w := dashboardCall(t, p, "admin", "execute", map[string]string{"preview_id": preview.ID}); w.Code != http.StatusOK || api.mutations != 0 || api.placements != 0 {
		t.Fatalf("not-international execute changed state: %d", w.Code)
	}

	status = http.StatusServiceUnavailable
	if w := dashboardCall(t, p, "admin", "preview", dashboard.Input{Action: internationalOnboardingAction, Username: "student"}); w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), testStudentEmail) {
		t.Fatalf("lookup failure: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		actor, username string
		status          int
	}{{"existing", "student", http.StatusForbidden}, {"admin", "local", http.StatusConflict}, {"admin", "missing", http.StatusBadRequest}} {
		if w := dashboardCall(t, p, tc.actor, "preview", dashboard.Input{Action: internationalOnboardingAction, Username: tc.username}); w.Code != tc.status {
			t.Fatalf("%s previewing %s: %d", tc.actor, tc.username, w.Code)
		}
	}
	if api.mutations != 0 || api.placements != 0 {
		t.Fatal("rejected previews changed state")
	}
}
