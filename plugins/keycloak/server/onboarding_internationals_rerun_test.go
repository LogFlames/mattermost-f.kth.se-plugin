package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestForceSyncInternationalsCommandRegistrationFollowsSetting(t *testing.T) {
	p, api := newInternationalTestPlugin(t, map[string]any{"internationalstudents_forcesynccommandenabled": false})
	international, status := true, 0
	lookups := keycloakInternationalServer(t, &international, &status)
	if api.commands[forceSyncInternationalsTrigger] {
		t.Fatal("command registered while its setting is off")
	}
	runForceSync(p, "admin", "@student")
	if *lookups != 0 || api.mutations != 0 || api.placements != 0 {
		t.Fatal("disabled command executed")
	}

	api.settings["internationalstudents_forcesynccommandenabled"] = true
	if err := p.OnConfigurationChange(); err != nil || !api.commands[forceSyncInternationalsTrigger] {
		t.Fatalf("command not registered after enabling: %v", err)
	}
	api.settings["internationalstudents_onoffbool"] = false
	if err := p.OnConfigurationChange(); err != nil || api.commands[forceSyncInternationalsTrigger] {
		t.Fatalf("command stayed registered while onboarding is disabled: %v", err)
	}
	api.settings["internationalstudents_onoffbool"] = true
	api.settings["internationalstudents_forcesynccommandenabled"] = false
	if err := p.OnConfigurationChange(); err != nil || api.commands[forceSyncInternationalsTrigger] {
		t.Fatalf("command not unregistered after disabling: %v", err)
	}
}

func TestForceSyncInternationalsRejectsUnauthorizedAndIneligibleUsers(t *testing.T) {
	p, api := newInternationalTestPlugin(t, nil)
	international, status := true, 0
	lookups := keycloakInternationalServer(t, &international, &status)
	runForceSync(p, "existing", "@student")
	runForceSync(p, "admin", "@local")
	runForceSync(p, "admin", "")
	if *lookups != 0 || api.mutations != 0 || api.placements != 0 || len(api.posts("audit")) != 0 {
		t.Fatal("rejected re-run had side effects")
	}
}

func TestForceSyncInternationalsRerunsAllStepsIdempotently(t *testing.T) {
	p, api := newInternationalTestPlugin(t, nil)
	international, status := true, 0
	keycloakInternationalServer(t, &international, &status)

	text := runForceSync(p, "admin", "student")
	api.assertOnboarded(t)
	if api.placements != 1 || !strings.Contains(text, "@student") {
		t.Fatalf("unexpected first run: placements=%d text=%q", api.placements, text)
	}
	audits := api.posts("audit")
	if len(audits) != 1 || !strings.Contains(audits[0], "`admin`") || !strings.Contains(audits[0], "`student`") || !strings.Contains(audits[0], "succeeded") {
		t.Fatalf("unexpected audit: %v", audits)
	}

	mutations := api.mutations
	runForceSync(p, "admin", "@student")
	api.assertOnboarded(t)
	if api.mutations != mutations || api.placements != 2 || len(api.posts("errors")) != 0 {
		t.Fatalf("re-run was not idempotent: mutations %d -> %d, placements=%d", mutations, api.mutations, api.placements)
	}
}

func TestForceSyncInternationalsReportsPartialFailure(t *testing.T) {
	p, api := newInternationalTestPlugin(t, nil)
	international, status := true, 0
	keycloakInternationalServer(t, &international, &status)
	api.failMute = true
	runForceSync(p, "admin", "@student")
	if !api.teamMembers[testSwedishTeam+"/student"] || !slices.Contains(p.getConfiguration().InternationalStudents_Users, "student") {
		t.Fatal("successful steps were not applied")
	}
	audits, errorsPosted := api.posts("audit"), api.posts("errors")
	if len(audits) != 1 || !strings.Contains(audits[0], "partial") || !strings.Contains(audits[0], "muting") {
		t.Fatalf("partial outcome not audited: %v", audits)
	}
	if len(errorsPosted) != 1 || !strings.Contains(errorsPosted[0], "partial") || !strings.Contains(errorsPosted[0], "`student`") {
		t.Fatalf("partial outcome not reported: %v", errorsPosted)
	}
}

func TestInternationalOnboardingNotInternationalIsNoop(t *testing.T) {
	p, api := newInternationalTestPlugin(t, nil)
	international, status := false, 0
	lookups := keycloakInternationalServer(t, &international, &status)

	p.UserHasBeenCreated(nil, api.user("student"))
	runForceSync(p, "admin", "@student")
	if *lookups != 2 || api.mutations != 0 || api.placements != 0 || len(api.posts("errors")) != 0 {
		t.Fatalf("non-international user changed: lookups=%d mutations=%d", *lookups, api.mutations)
	}
	if audits := api.posts("audit"); len(audits) != 1 || !strings.Contains(audits[0], "not international") {
		t.Fatalf("not-international outcome not audited: %v", audits)
	}
}

func TestInternationalOnboardingKeycloakFailureHasNoSideEffects(t *testing.T) {
	p, api := newInternationalTestPlugin(t, nil)
	international, status := true, http.StatusServiceUnavailable
	lookups := keycloakInternationalServer(t, &international, &status)

	p.UserHasBeenCreated(nil, api.user("student"))
	errorsPosted := api.posts("errors")
	if api.mutations != 0 || api.placements != 0 || len(errorsPosted) != 1 ||
		!strings.Contains(errorsPosted[0], "`student`") || !strings.Contains(errorsPosted[0], "re-run") || strings.Contains(errorsPosted[0], testStudentEmail) {
		t.Fatalf("automatic onboarding lookup failure: mutations=%d posts=%v", api.mutations, errorsPosted)
	}

	runForceSync(p, "admin", "@student")
	if api.mutations != 0 || api.placements != 0 || len(api.posts("errors")) != 2 {
		t.Fatal("manual re-run lookup failure changed state or was not reported")
	}
	if audits := api.posts("audit"); len(audits) != 1 || !strings.Contains(audits[0], "failed") {
		t.Fatalf("lookup failure not audited: %v", audits)
	}
	if *lookups != 2 {
		t.Fatalf("expected one lookup per attempt, got %d", *lookups)
	}
}

func TestAutomaticInternationalOnboardingRunsAllSteps(t *testing.T) {
	p, api := newInternationalTestPlugin(t, nil)
	international, status := true, 0
	keycloakInternationalServer(t, &international, &status)
	p.UserHasBeenCreated(nil, api.user("student"))
	api.assertOnboarded(t)
	if api.placements != 1 || len(api.posts("errors")) != 0 {
		t.Fatalf("unexpected automatic onboarding: placements=%d errors=%v", api.placements, api.posts("errors"))
	}
}
