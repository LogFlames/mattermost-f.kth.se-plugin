package main

import (
	"fmt"
	"strings"
	"sync"

	"github.com/mattermost/mattermost/server/public/model"
)

const forceSyncInternationalsTrigger = "force_sync_internationals"

var forceSyncInternationalsCommandLock sync.Mutex

// forceSyncInternationalsCommandEnabled reports whether the per-user re-run
// command may be registered and executed.
func forceSyncInternationalsCommandEnabled(config *configuration) bool {
	return config.InternationalStudents_OnOffBool && config.InternationalStudents_ForceSyncCommandEnabled
}

// syncForceSyncInternationalsCommand registers or unregisters the command to
// match the current configuration.
func (p *Plugin) syncForceSyncInternationalsCommand() error {
	forceSyncInternationalsCommandLock.Lock()
	defer forceSyncInternationalsCommandLock.Unlock()
	if !forceSyncInternationalsCommandEnabled(p.getConfiguration()) {
		if err := p.API.UnregisterCommand("", forceSyncInternationalsTrigger); err != nil {
			return fmt.Errorf("unregister /%s: %w", forceSyncInternationalsTrigger, err)
		}
		return nil
	}
	command := &model.Command{
		Trigger:          forceSyncInternationalsTrigger,
		AutoComplete:     true,
		AutoCompleteHint: "@username",
		AutoCompleteDesc: "Re-run international student onboarding for one user (system admins only)",
	}
	command.AutocompleteData = model.NewAutocompleteData(command.Trigger, command.AutoCompleteHint, command.AutoCompleteDesc)
	command.AutocompleteData.RoleID = model.SystemAdminRoleId
	command.AutocompleteData.AddTextArgument("Mattermost user", "@username", "")
	if err := p.API.RegisterCommand(command); err != nil {
		return fmt.Errorf("register /%s: %w", forceSyncInternationalsTrigger, err)
	}
	return nil
}

// forceSyncInternationals re-runs every international onboarding step for one user.
func (p *Plugin) forceSyncInternationals(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	if !forceSyncInternationalsCommandEnabled(p.getConfiguration()) {
		response.Text = "This command is disabled."
		return response, nil
	}
	if !p.API.HasPermissionTo(args.UserId, model.PermissionManageSystem) {
		response.Text = "Only system admins can run /force_sync_internationals."
		return response, nil
	}
	fields := strings.Fields(args.Command)
	if len(fields) != 2 {
		response.Text = "Usage: `/force_sync_internationals @username`"
		return response, nil
	}
	reference := fields[1]
	if !strings.HasPrefix(reference, "@") {
		reference = "@" + reference
	}
	user, err := p.migrationMattermostUser(reference)
	if err != nil {
		response.Text = "Could not find that Mattermost user. Check the username and try again."
		return response, nil
	}
	if err := validateInternationalOnboardingTarget(user); err != nil {
		response.Text = fmt.Sprintf("Cannot re-run international onboarding for @%s: %s. Nothing was changed.", user.Username, err)
		return response, nil
	}

	international, err := p.isActuallyInternational(user.Email)
	if err != nil {
		p.reportError("International onboarding re-run failed because the Keycloak lookup failed; nothing was changed", "user_id", user.Id, "requester_id", args.UserId, "error", err)
		p.audit(fmt.Sprintf("User `%s` re-ran international onboarding for user `%s`: failed, Keycloak lookup failed, nothing was changed.", args.UserId, user.Id))
		response.Text = fmt.Sprintf("Could not check @%s in Keycloak. Nothing was changed. Check the error channel or server logs and try again.", user.Username)
		return response, nil
	}
	if !international {
		p.audit(fmt.Sprintf("User `%s` re-ran international onboarding for user `%s`: not international according to Keycloak, nothing was changed.", args.UserId, user.Id))
		response.Text = fmt.Sprintf("@%s is not an international student according to Keycloak. Nothing was changed.", user.Username)
		return response, nil
	}

	enabled := func() bool {
		return forceSyncInternationalsCommandEnabled(p.getConfiguration()) && p.API.HasPermissionTo(args.UserId, model.PermissionManageSystem)
	}
	outcome := p.applyInternationalOnboarding(user.Id, enabled)
	p.reportInternationalOnboardingRerun(args.UserId, user.Id, outcome)
	response.Text = internationalOnboardingRerunMessage("@"+user.Username, outcome)
	return response, nil
}

// reportInternationalOnboardingRerun audits a manual re-run and reports any failed steps.
func (p *Plugin) reportInternationalOnboardingRerun(requesterID, userID string, outcome internationalOnboardingOutcome) {
	if err := outcome.Err(); err != nil {
		p.reportError("International onboarding re-run "+outcome.Status(), "user_id", userID, "requester_id", requesterID, "failed_steps", strings.Join(outcome.FailedSteps(), ", "), "error", err)
	}
	failed := ""
	if outcome.Failed() > 0 {
		failed = "; failed steps: " + strings.Join(outcome.FailedSteps(), ", ")
	}
	p.audit(fmt.Sprintf("User `%s` re-ran international onboarding for user `%s`: %s, %d of %d steps completed%s.", requesterID, userID, outcome.Status(), outcome.Completed(), len(outcome.Steps), failed))
}

func internationalOnboardingRerunMessage(user string, outcome internationalOnboardingOutcome) string {
	switch outcome.Status() {
	case "succeeded":
		return fmt.Sprintf("Re-ran international onboarding for %s: teams, channels, tracking, and muting are up to date. Category placement may still be queued.", user)
	case "partial":
		return fmt.Sprintf("International onboarding for %s partially completed. Failed steps: %s. The errors were reported; re-run after resolving them.", user, strings.Join(outcome.FailedSteps(), ", "))
	default:
		return fmt.Sprintf("International onboarding for %s failed. Failed steps: %s. The errors were reported; re-run after resolving them.", user, strings.Join(outcome.FailedSteps(), ", "))
	}
}
