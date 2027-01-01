package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/googlehttp"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
)

// Dashboard actions that reuse the /keycloak account operations.
const (
	keycloakResetPasswordAction   = "keycloak_reset_password"
	keycloakBanAction             = "keycloak_ban"
	keycloakUnbanAction           = "keycloak_unban"
	keycloakLoginMethodAction     = "keycloak_set_login_method"
	keycloakMigrateGoogleAction   = "keycloak_migrate_google"
	keycloakMigrateKeycloakAction = "keycloak_migrate_keycloak"
	keycloakDeleteAction          = "keycloak_delete"
)

const maxKeycloakBanReasonLength = 500

func isKeycloakAccountAction(action string) bool {
	switch action {
	case keycloakResetPasswordAction, keycloakBanAction, keycloakUnbanAction, keycloakLoginMethodAction, keycloakMigrateGoogleAction, keycloakMigrateKeycloakAction, keycloakDeleteAction:
		return true
	}
	return false
}

func (p *Plugin) keycloakAccountActionAvailable(action string, config *configuration) bool {
	if action == keycloakMigrateGoogleAction || action == keycloakMigrateKeycloakAction {
		return config.MigrationEnabled
	}
	return isKeycloakAccountAction(action) && config.KeycloakEnabled
}

// dashboardTargetUser resolves a dashboard username with or without "@".
func (p *Plugin) dashboardTargetUser(username string) (*model.User, *model.AppError) {
	reference := strings.TrimPrefix(strings.TrimSpace(username), "@")
	if reference == "" || len(reference) > model.UserNameMaxLength {
		return nil, dashboard.Error(http.StatusBadRequest, "Enter a Mattermost username.")
	}
	user, err := p.migrationMattermostUser("@" + reference)
	if err != nil {
		return nil, dashboard.Error(http.StatusBadRequest, "Could not find that Mattermost user. Check the username and try again.")
	}
	return user, nil
}

func (p *Plugin) requireKeycloakCredentials() *model.AppError {
	config := p.getConfiguration()
	if config.KeycloakClientID == "" || config.KeycloakClientSecret == "" {
		return dashboard.Error(http.StatusBadRequest, "Configure the Keycloak client credentials in the System Console first.")
	}
	return nil
}

func googleCredentialsConfigured(config *configuration) bool {
	return config.KeycloakMigrationGoogleServiceAccountKey != "" && config.KeycloakMigrationGoogleAdminEmail != ""
}

func (p *Plugin) requireGoogleCredentials() *model.AppError {
	if !googleCredentialsConfigured(p.getConfiguration()) {
		return dashboard.Error(http.StatusBadRequest, "Configure the Google service account key and delegated administrator in the System Console first.")
	}
	return nil
}

// dashboardPlanError shows expected preconditions and hides raw API errors.
func (p *Plugin) dashboardPlanError(action string, err error) *model.AppError {
	var precondition keycloakPrecondition
	if errors.As(err, &precondition) {
		return dashboard.Error(http.StatusConflict, err.Error())
	}
	p.API.LogWarn("Dashboard Keycloak account lookup failed", "action", action, "error", err.Error())
	return dashboard.Error(http.StatusBadGateway, "Could not check the accounts in Keycloak, Google, or Mattermost. Nothing was changed. Check the server log for details.")
}

func rejectParams(input dashboard.Input, keys ...string) *model.AppError {
	for _, key := range keys {
		if input.Param(key) != "" {
			return dashboard.Error(http.StatusBadRequest, fmt.Sprintf("Leave %s empty for this action.", key))
		}
	}
	return nil
}

func activeLabel(user *model.User) string {
	if user.DeleteAt != 0 {
		return "Deactivated"
	}
	return "Active"
}

func authServiceLabel(service string) string {
	switch service {
	case model.ServiceOpenid:
		return "Google/OpenID"
	case model.UserAuthServiceSaml:
		return "Keycloak/SAML"
	case "":
		return "Email/password"
	}
	return service
}

func keycloakLoginLabel(user *keycloakUserRepresentation) string {
	if _, ok := user.Attributes["allowMattermostLogin"]; !ok {
		return "Not set"
	}
	if keycloakMigrationAttributeIsTrue(user, "allowMattermostLogin") {
		return "Allowed"
	}
	return "Not allowed"
}

func keycloakAccountLabel(user *keycloakUserRepresentation) string {
	return "Keycloak account " + user.Username
}

func attributeLabel(value string) string {
	if value == "" {
		return "Not set"
	}
	return value
}

// keycloakDashboardResult converts a shared operation result for the dashboard.
func keycloakDashboardResult(result keycloakOperationResult) map[string]any {
	switch result.Outcome {
	case keycloakApplied:
		return map[string]any{"completed": 1, "failed": 0, "queued": 0, "status": "applied", "message": result.Summary}
	case keycloakPartial:
		return map[string]any{"completed": 0, "failed": 1, "queued": 0, "status": "partial", "message": "Partially applied or outcome unknown: " + result.Summary}
	}
	return map[string]any{"completed": 0, "failed": 1, "queued": 0, "status": "failed", "message": result.Summary}
}

func keycloakDashboardFailure(message string) map[string]any {
	return map[string]any{"completed": 0, "failed": 1, "queued": 0, "status": "failed", "message": message}
}

func (p *Plugin) reportDashboardOutcome(action string, user *model.User, result keycloakOperationResult, secrets ...string) {
	if result.Outcome == keycloakApplied {
		return
	}
	text := result.Text
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	p.reportError("Dashboard Keycloak action failed", "action", action, "user_id", user.Id, "error", errors.New(text))
}

func (p *Plugin) buildKeycloakAccountPreview(action string, input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	switch action {
	case keycloakResetPasswordAction:
		return p.buildKeycloakResetPasswordPreview(input)
	case keycloakBanAction, keycloakUnbanAction:
		return p.buildKeycloakBanPreview(input)
	case keycloakLoginMethodAction:
		return p.buildKeycloakLoginMethodPreview(input)
	case keycloakMigrateGoogleAction:
		return p.buildKeycloakMigrateGooglePreview(input)
	case keycloakMigrateKeycloakAction:
		plan, err := p.resolveDashboardMigrationToKeycloak(input)
		if err != nil {
			return nil, err
		}
		return plan.preview(), nil
	case keycloakDeleteAction:
		return p.buildKeycloakDeletePreview(input)
	}
	return nil, dashboard.Error(http.StatusBadRequest, "Choose an implemented dashboard action.")
}

func (p *Plugin) applyKeycloakAccountAction(ctx context.Context, actorID string, input dashboard.Input, preview *dashboard.Preview) map[string]any {
	if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) || !p.keycloakAccountActionAvailable(input.Action, p.getConfiguration()) {
		return keycloakDashboardFailure("Stopped because the dashboard or feature was disabled. Nothing was changed.")
	}
	switch input.Action {
	case keycloakResetPasswordAction:
		return p.applyKeycloakResetPasswordAction(input)
	case keycloakBanAction, keycloakUnbanAction:
		return p.applyKeycloakBanAction(actorID, input)
	case keycloakLoginMethodAction:
		return p.applyKeycloakLoginMethodAction(actorID, input)
	case keycloakMigrateGoogleAction:
		return p.applyKeycloakMigrateGoogleAction(actorID, input)
	case keycloakMigrateKeycloakAction:
		return p.applyDashboardMigrationToKeycloak(ctx, actorID, input, preview)
	case keycloakDeleteAction:
		return p.applyKeycloakDeleteAction(actorID, input)
	}
	return keycloakDashboardFailure("Choose an implemented dashboard action.")
}

func (p *Plugin) replanFailed(action string, err *model.AppError) map[string]any {
	p.reportError("Dashboard Keycloak action could not be re-verified", "action", action, "error", errors.New(err.DetailedError))
	return keycloakDashboardFailure("The accounts could not be verified again. Nothing was changed. Generate a new preview.")
}

// Password reset.

func (p *Plugin) resolveKeycloakResetPassword(input dashboard.Input) (*model.User, *keycloakUserRepresentation, *model.AppError) {
	if err := p.requireKeycloakCredentials(); err != nil {
		return nil, nil, err
	}
	user, appErr := p.dashboardTargetUser(input.Username)
	if appErr != nil {
		return nil, nil, appErr
	}
	account, err := p.keycloakPasswordResetAccount(user)
	if err != nil {
		return nil, nil, p.dashboardPlanError(keycloakResetPasswordAction, err)
	}
	return user, account, nil
}

func (p *Plugin) buildKeycloakResetPasswordPreview(input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	user, account, appErr := p.resolveKeycloakResetPassword(input)
	if appErr != nil {
		return nil, appErr
	}
	return &dashboard.Preview{
		Summary: "Reset the Keycloak password for @" + user.Username + ".",
		Warnings: []string{
			"The current Keycloak password stops working. A new temporary password is shown to you once after applying; the user must change it at first login.",
		},
		Changes: []dashboard.Change{{Kind: "reset_password", UserID: user.Id, Username: user.Username, Channel: keycloakAccountLabel(account), Before: "Current password", After: "New temporary password"}},
	}, nil
}

func (p *Plugin) applyKeycloakResetPasswordAction(input dashboard.Input) map[string]any {
	user, account, appErr := p.resolveKeycloakResetPassword(input)
	if appErr != nil {
		return p.replanFailed(input.Action, appErr)
	}
	password, err := p.resetKeycloakAccountPassword(account)
	if err != nil {
		p.reportError("Dashboard Keycloak password reset failed", "user_id", user.Id, "error", err)
		return map[string]any{"completed": 0, "failed": 1, "queued": 0, "status": "partial",
			"message": "Partially applied or outcome unknown: the password reset failed or its outcome is unknown. Reset the password again to get a usable temporary password."}
	}
	return map[string]any{
		"completed": 1, "failed": 0, "queued": 0, "status": "applied",
		"message":                  fmt.Sprintf("Reset the password for @%s's %s. The user must change the temporary password at first login.", user.Username, keycloakAccountLabel(account)),
		dashboard.SecretsResultKey: []dashboard.Secret{{Label: "Temporary password for @" + user.Username, Value: password}},
	}
}

// Ban and unban.

type keycloakBanInput struct {
	user    *model.User
	account *keycloakUserRepresentation
	ban     bool
	reason  string
}

func (p *Plugin) resolveKeycloakBan(input dashboard.Input) (*keycloakBanInput, *model.AppError) {
	ban := input.Action == keycloakBanAction
	// Collapse whitespace as the slash command does when joining its arguments.
	reason := strings.Join(strings.Fields(input.Params["reason"]), " ")
	if ban && reason == "" {
		return nil, dashboard.Error(http.StatusBadRequest, "Enter a ban reason.")
	}
	if utf8.RuneCountInString(reason) > maxKeycloakBanReasonLength {
		return nil, dashboard.Error(http.StatusBadRequest, fmt.Sprintf("Keep the ban reason to at most %d characters.", maxKeycloakBanReasonLength))
	}
	if !ban && reason != "" {
		return nil, dashboard.Error(http.StatusBadRequest, "Leave reason empty when unbanning.")
	}
	if err := p.requireKeycloakCredentials(); err != nil {
		return nil, err
	}
	user, appErr := p.dashboardTargetUser(input.Username)
	if appErr != nil {
		return nil, appErr
	}
	account, err := p.keycloakLinkedAccount(user)
	if err != nil {
		return nil, p.dashboardPlanError(input.Action, err)
	}
	return &keycloakBanInput{user: user, account: account, ban: ban, reason: reason}, nil
}

func (p *Plugin) buildKeycloakBanPreview(input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	target, appErr := p.resolveKeycloakBan(input)
	if appErr != nil {
		return nil, appErr
	}
	user := target.user
	before := "Not banned"
	if keycloakMigrationAttributeIsTrue(target.account, "accountBanned") {
		before = "Banned"
	}
	preview := &dashboard.Preview{Warnings: []string{}}
	banChange := dashboard.Change{Kind: "keycloak_ban", UserID: user.Id, Username: user.Username, Channel: keycloakAccountLabel(target.account), Before: before, After: "Not banned"}
	activeChange := dashboard.Change{Kind: "mattermost_active", UserID: user.Id, Username: user.Username, Channel: "Mattermost account", Before: activeLabel(user), After: activeLabel(user)}
	if target.ban {
		preview.Summary = "Ban @" + user.Username + " in Keycloak and deactivate their Mattermost account."
		banChange.After = "Banned: " + target.reason
		activeChange.After = "Deactivated"
	} else {
		preview.Summary = "Unban @" + user.Username + " in Keycloak."
		preview.Warnings = append(preview.Warnings, "The Mattermost account is not reactivated. Reactivate it separately if needed.")
	}
	if p.getConfiguration().KeycloakModerationLogChannelID != "" {
		preview.Warnings = append(preview.Warnings, "A post naming you, the user, and any ban reason is made in the moderation log channel.")
	}
	preview.Changes = []dashboard.Change{banChange, activeChange}
	return preview, nil
}

func (p *Plugin) applyKeycloakBanAction(actorID string, input dashboard.Input) map[string]any {
	target, appErr := p.resolveKeycloakBan(input)
	if appErr != nil {
		return p.replanFailed(input.Action, appErr)
	}
	result := p.applyKeycloakBan(actorID, target.user, target.account, target.ban, target.reason)
	p.reportDashboardOutcome(input.Action, target.user, result)
	return keycloakDashboardResult(result)
}

// Login method.

func (p *Plugin) resolveKeycloakLoginMethod(input dashboard.Input) (*keycloakLoginMethodPlan, *model.AppError) {
	var target string
	switch input.Param("method") {
	case "google":
		target = model.ServiceOpenid
	case "saml":
		target = model.UserAuthServiceSaml
	default:
		return nil, dashboard.Error(http.StatusBadRequest, "Choose the login method: google or saml.")
	}
	if err := p.requireKeycloakCredentials(); err != nil {
		return nil, err
	}
	if err := p.requireGoogleCredentials(); err != nil {
		return nil, err
	}
	user, appErr := p.dashboardTargetUser(input.Username)
	if appErr != nil {
		return nil, appErr
	}
	plan, err := p.planKeycloakLoginMethod(user, target)
	if err != nil {
		return nil, p.dashboardPlanError(input.Action, err)
	}
	return plan, nil
}

func (p *Plugin) buildKeycloakLoginMethodPreview(input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	plan, appErr := p.resolveKeycloakLoginMethod(input)
	if appErr != nil {
		return nil, appErr
	}
	user := plan.user
	login := "Not allowed"
	if plan.target == model.UserAuthServiceSaml {
		login = "Allowed"
	}
	return &dashboard.Preview{
		Summary:  "Set @" + user.Username + " to " + authServiceLabel(plan.target) + " login.",
		Warnings: []string{"If the second change fails, the first change is rolled back."},
		Changes: []dashboard.Change{
			{Kind: "auth_service", UserID: user.Id, Username: user.Username, Channel: "Mattermost login method", Before: authServiceLabel(user.AuthService), After: authServiceLabel(plan.target)},
			{Kind: "keycloak_login", UserID: user.Id, Username: user.Username, Channel: "Keycloak Mattermost login", Before: keycloakLoginLabel(plan.keycloakUser), After: login},
		},
	}, nil
}

func (p *Plugin) applyKeycloakLoginMethodAction(actorID string, input dashboard.Input) map[string]any {
	plan, appErr := p.resolveKeycloakLoginMethod(input)
	if appErr != nil {
		return p.replanFailed(input.Action, appErr)
	}
	result := p.applyKeycloakLoginMethod(actorID, plan)
	p.reportDashboardOutcome(input.Action, plan.user, result)
	return keycloakDashboardResult(result)
}

// Deletion.

func (p *Plugin) resolveKeycloakDeletion(input dashboard.Input) (*keycloakDeletionPlan, *model.AppError) {
	var deactivate bool
	switch input.Param("deactivate") {
	case "":
	case "true":
		deactivate = true
	default:
		return nil, dashboard.Error(http.StatusBadRequest, "Set deactivate to true or leave it empty.")
	}
	var mode, reference string
	switch input.Param("mode") {
	case "mattermost":
		if strings.TrimSpace(input.Email) != "" {
			return nil, dashboard.Error(http.StatusBadRequest, "Leave the email empty when deleting by Mattermost user.")
		}
		user, appErr := p.dashboardTargetUser(input.Username)
		if appErr != nil {
			return nil, appErr
		}
		mode, reference = "by-authdata", "@"+user.Username
	case "email":
		if strings.TrimSpace(input.Username) != "" {
			return nil, dashboard.Error(http.StatusBadRequest, "Leave the username empty when deleting by email.")
		}
		mode, reference = "by-email", strings.TrimSpace(input.Email)
		if reference == "" || len(reference) > 254 {
			return nil, dashboard.Error(http.StatusBadRequest, "Enter the account's mattermostEmail address.")
		}
	default:
		return nil, dashboard.Error(http.StatusBadRequest, "Choose how to find the account: mattermost or email.")
	}
	if err := p.requireKeycloakCredentials(); err != nil {
		return nil, err
	}
	plan, err := p.planKeycloakDeletion(mode, reference, deactivate)
	if err != nil {
		return nil, p.dashboardPlanError(input.Action, err)
	}
	return plan, nil
}

func (p *Plugin) buildKeycloakDeletePreview(input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	plan, appErr := p.resolveKeycloakDeletion(input)
	if appErr != nil {
		return nil, appErr
	}
	account := plan.account
	change := dashboard.Change{
		Kind: "delete_keycloak_account", Channel: "Keycloak ID " + account.ID,
		Before: fmt.Sprintf("Keycloak account %s · %s (%s: %s)", account.Username, attributeLabel(account.Email), plan.attribute, plan.value),
		After:  "Permanently deleted",
	}
	preview := &dashboard.Preview{
		Summary:  "Permanently delete the Keycloak account for " + plan.label + ".",
		Warnings: []string{"Deletion is permanent and cannot be undone."},
	}
	if plan.user != nil {
		change.UserID, change.Username = plan.user.Id, plan.user.Username
	}
	preview.Changes = []dashboard.Change{change}
	switch {
	case plan.deactivate:
		user := plan.user
		preview.Changes = append(preview.Changes, dashboard.Change{Kind: "mattermost_active", UserID: user.Id, Username: user.Username, Channel: "Mattermost account", Before: activeLabel(user), After: "Deactivated"})
		preview.Warnings = append(preview.Warnings, "Mattermost deactivation is attempted only after the Keycloak account is deleted.")
	case plan.user == nil:
		preview.Warnings = append(preview.Warnings, "The Mattermost account is not deactivated. A user relying on Keycloak/SAML can no longer log in through Keycloak.")
	case plan.user.AuthService == model.UserAuthServiceSaml:
		preview.Warnings = append(preview.Warnings, "The Mattermost account is not deactivated, but the user can no longer log in through Keycloak/SAML.")
	}
	return preview, nil
}

func (p *Plugin) applyKeycloakDeleteAction(actorID string, input dashboard.Input) map[string]any {
	plan, appErr := p.resolveKeycloakDeletion(input)
	if appErr != nil {
		return p.replanFailed(input.Action, appErr)
	}
	result := p.applyKeycloakDeletion(actorID, plan)
	if result.Outcome != keycloakApplied {
		p.reportError("Dashboard Keycloak action failed", "action", input.Action, "error", errors.New(result.Text))
	}
	return keycloakDashboardResult(result)
}

// Google migration.

type keycloakGoogleMigrationInput struct {
	migration   *googleMigrationPlan
	unmigration *googleUnmigrationPlan
}

func (p *Plugin) resolveKeycloakGoogleMigration(input dashboard.Input) (*keycloakGoogleMigrationInput, *model.AppError) {
	mode, login := input.Param("mode"), input.Param("login")
	if login != "" && login != "google" && login != "saml" {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose the login method: google, saml, or empty for the default.")
	}
	var identifier, orgUnit string
	switch mode {
	case "create-kth":
		if err := rejectParams(input, "google_email"); err != nil {
			return nil, err
		}
		identifier, orgUnit = input.Param("kth_id"), input.Param("org_unit")
		if identifier == "" || strings.Contains(identifier, "@") || validateFysiksektionenEmail(identifier+"@fysiksektionen.se") != nil {
			return nil, dashboard.Error(http.StatusBadRequest, "Enter the user's KTH ID, without @kth.se.")
		}
	case "create-external", "bind":
		rejected := []string{"kth_id"}
		if mode == "bind" {
			rejected = append(rejected, "org_unit")
		}
		if err := rejectParams(input, rejected...); err != nil {
			return nil, err
		}
		identifier, orgUnit = input.Param("google_email"), input.Param("org_unit")
		if err := validateFysiksektionenEmail(identifier); err != nil || len(identifier) > 254 {
			return nil, dashboard.Error(http.StatusBadRequest, "Enter a valid @fysiksektionen.se Google address.")
		}
	case "unmigrate":
		if err := rejectParams(input, "kth_id", "google_email", "org_unit", "login"); err != nil {
			return nil, err
		}
	default:
		return nil, dashboard.Error(http.StatusBadRequest, "Choose a migration mode: create-kth, create-external, bind, or unmigrate.")
	}
	if mode == "create-kth" || mode == "create-external" {
		if orgUnit == "" || len(orgUnit) > 64 {
			return nil, dashboard.Error(http.StatusBadRequest, "Choose an org unit key.")
		}
	}
	// create-external keeps Keycloak/SAML by default; the others switch to Google.
	keep := login == "saml" || (mode == "create-external" && login == "")
	if err := p.requireKeycloakCredentials(); err != nil {
		return nil, err
	}
	if mode != "unmigrate" {
		if err := p.requireGoogleCredentials(); err != nil {
			return nil, err
		}
	}
	user, appErr := p.dashboardTargetUser(input.Username)
	if appErr != nil {
		return nil, appErr
	}
	if user.DeleteAt != 0 {
		return nil, dashboard.Error(http.StatusConflict, "Deactivated Mattermost accounts cannot be migrated or unmigrated.")
	}
	if mode == "unmigrate" {
		plan, err := p.planGoogleUnmigration(user)
		if err != nil {
			return nil, p.dashboardPlanError(input.Action, err)
		}
		return &keycloakGoogleMigrationInput{unmigration: plan}, nil
	}
	plan, err := p.planGoogleMigration(mode, user, identifier, orgUnit, keep)
	if err != nil {
		return nil, p.dashboardPlanError(input.Action, err)
	}
	return &keycloakGoogleMigrationInput{migration: plan}, nil
}

// checkGoogleMigrationTarget performs the read-only conflict checks the
// command runs only after creating or binding the Google account.
func (p *Plugin) checkGoogleMigrationTarget(plan *googleMigrationPlan) *model.AppError {
	config := p.getConfiguration()
	if plan.googleUser != nil {
		if err := p.checkGoogleMigrationConflicts(plan.user, plan.googleUser.ID); err != nil {
			return p.dashboardPlanError(keycloakMigrateGoogleAction, err)
		}
		if err := p.checkKeycloakMigrationConflicts(plan.googleUser.ID, plan.googleUser.PrimaryEmail, plan.keycloakUser.ID); err != nil {
			return p.dashboardPlanError(keycloakMigrateGoogleAction, err)
		}
		return nil
	}
	_, err := p.getGoogleUser(keycloakMigrationGoogleServiceAccountKey, config.KeycloakMigrationGoogleAdminEmail, plan.googleEmail)
	var apiErr *googlehttp.APIError
	if err == nil {
		return dashboard.Error(http.StatusConflict, fmt.Sprintf("Google account %q already exists. Use bind instead.", plan.googleEmail))
	}
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
		return p.dashboardPlanError(keycloakMigrateGoogleAction, err)
	}
	for _, query := range []struct {
		parameter, value string
		exact            bool
	}{{"email", plan.googleEmail, true}, {"q", "mattermostEmail:" + plan.googleEmail, false}} {
		existing, err := p.findKeycloakUserByQuery(query.parameter, query.value, query.exact)
		if err != nil {
			return p.dashboardPlanError(keycloakMigrateGoogleAction, err)
		}
		if existing != nil && existing.ID != plan.keycloakUser.ID {
			return dashboard.Error(http.StatusConflict, fmt.Sprintf("Keycloak account conflict: Google e-mail %q is already used by another Keycloak account.", plan.googleEmail))
		}
	}
	return nil
}

func (p *Plugin) buildKeycloakMigrateGooglePreview(input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	target, appErr := p.resolveKeycloakGoogleMigration(input)
	if appErr != nil {
		return nil, appErr
	}
	if target.unmigration != nil {
		return googleUnmigrationPreview(target.unmigration), nil
	}
	plan := target.migration
	if appErr := p.checkGoogleMigrationTarget(plan); appErr != nil {
		return nil, appErr
	}
	user, keycloakUser := plan.user, plan.keycloakUser
	preview := &dashboard.Preview{Warnings: []string{}, Changes: []dashboard.Change{}}
	change := func(kind, subject, before, after string) {
		if before != after {
			preview.Changes = append(preview.Changes, dashboard.Change{Kind: kind, UserID: user.Id, Username: user.Username, Channel: subject, Before: before, After: after})
		}
	}
	googleID, googleEmail := "ID of the new Google account", plan.googleEmail
	if plan.googleUser != nil {
		googleID, googleEmail = plan.googleUser.ID, plan.googleUser.PrimaryEmail
		preview.Summary = fmt.Sprintf("Bind @%s to the existing Google account %s.", user.Username, googleEmail)
		change("google_account", "Google account", googleEmail+" (Google ID "+googleID+")", "Bound to @"+user.Username)
		if alternative := alternativeGoogleEmail(plan.googleEmail, keycloakUser.Email); alternative != "" {
			change("google_alternative_email", "Google alternative e-mail", "Current value", alternative)
		}
	} else {
		preview.Summary = fmt.Sprintf("Create the Google account %s for @%s and migrate them to it.", googleEmail, user.Username)
		change("google_account", "Google account", "No account", googleEmail+" with a temporary password")
		change("google_org_unit", "Google org unit", "None", plan.orgUnit)
		if alternative := alternativeGoogleEmail(googleEmail, keycloakUser.Email); alternative != "" {
			change("google_alternative_email", "Google alternative e-mail", "None", alternative)
		}
		preview.Warnings = append(preview.Warnings, "The Google account's temporary password is shown to you once after applying.")
	}
	targetService := model.ServiceOpenid
	if plan.keepKeycloakLogin {
		targetService = model.UserAuthServiceSaml
	}
	change("auth_service", "Mattermost login method", authServiceLabel(user.AuthService), authServiceLabel(targetService))
	change("auth_data", "Mattermost authentication ID", *user.AuthData, googleID)
	attribute := func(name, after string) {
		change("keycloak_attribute", "Keycloak "+name, attributeLabel(keycloakMigrationAttribute(keycloakUser, name)), attributeLabel(after))
	}
	change("keycloak_username", "Keycloak username", keycloakUser.Username, googleUsername(googleEmail))
	attribute("accountMigrated", keycloakBooleanString(true))
	attribute("migratedFromID", *user.AuthData)
	attribute("migratedFromUsername", keycloakUser.Username)
	attribute("mattermostID", googleID)
	attribute("mattermostEmail", googleEmail)
	attribute("allowProfileUpdates", keycloakBooleanString(false))
	attribute("allowMattermostLogin", keycloakBooleanString(plan.keepKeycloakLogin))
	preview.Warnings = append(preview.Warnings,
		keycloakLoginPermissionMessage(plan.keepKeycloakLogin),
		"You receive a DM with example messages to send to the user.",
		"If Mattermost cannot be updated, the Keycloak profile is restored, but a created or updated Google account is kept.")
	return preview, nil
}

func googleUnmigrationPreview(plan *googleUnmigrationPlan) *dashboard.Preview {
	user, keycloakUser := plan.user, plan.keycloakUser
	preview := &dashboard.Preview{
		Summary:  fmt.Sprintf("Unmigrate @%s from Google back to Keycloak account %s.", user.Username, keycloakUser.Username),
		Warnings: []string{"The Google account is not changed or deleted."},
		Changes:  []dashboard.Change{},
	}
	change := func(kind, subject, before, after string) {
		if before != after {
			preview.Changes = append(preview.Changes, dashboard.Change{Kind: kind, UserID: user.Id, Username: user.Username, Channel: subject, Before: before, After: after})
		}
	}
	change("auth_service", "Mattermost login method", authServiceLabel(user.AuthService), authServiceLabel(model.UserAuthServiceSaml))
	change("auth_data", "Mattermost authentication ID", *user.AuthData, plan.oldMattermostID)
	attribute := func(name, after string) {
		change("keycloak_attribute", "Keycloak "+name, attributeLabel(keycloakMigrationAttribute(keycloakUser, name)), attributeLabel(after))
	}
	change("keycloak_username", "Keycloak username", keycloakUser.Username, plan.oldMattermostUsername)
	attribute("accountMigrated", keycloakBooleanString(false))
	attribute("migratedFromID", "")
	attribute("migratedFromUsername", "")
	attribute("mattermostID", plan.oldMattermostID)
	attribute("mattermostEmail", "")
	attribute("allowProfileUpdates", keycloakBooleanString(true))
	attribute("allowMattermostLogin", keycloakBooleanString(true))
	return preview
}

func (p *Plugin) applyKeycloakMigrateGoogleAction(actorID string, input dashboard.Input) map[string]any {
	target, appErr := p.resolveKeycloakGoogleMigration(input)
	if appErr != nil {
		return p.replanFailed(input.Action, appErr)
	}
	if target.unmigration != nil {
		result := p.executeGoogleUnmigration(actorID, target.unmigration)
		p.reportDashboardOutcome(input.Action, target.unmigration.user, result)
		return keycloakDashboardResult(result)
	}
	plan := target.migration
	result := p.executeGoogleMigration(actorID, plan)
	p.reportDashboardOutcome(input.Action, plan.user, result.keycloakOperationResult, result.password)
	response := keycloakDashboardResult(result.keycloakOperationResult)
	if result.password != "" {
		response[dashboard.SecretsResultKey] = []dashboard.Secret{{
			Label: fmt.Sprintf("Temporary Google password for @%s (%s)", plan.user.Username, plan.googleEmail),
			Value: result.password,
		}}
	}
	return response
}

// serveAdminKeycloakOrgUnits lists the org-unit keys accepted by
// keycloak_migrate_google. It only reads from Google.
func (p *Plugin) serveAdminKeycloakOrgUnits(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	userID := r.Header.Get("Mattermost-User-Id")
	if userID == "" {
		fail(http.StatusUnauthorized, "Sign in to use the admin dashboard.")
		return
	}
	if !p.API.HasPermissionTo(userID, model.PermissionManageSystem) {
		fail(http.StatusForbidden, "Only system admins can access the admin dashboard.")
		return
	}
	config := p.getConfiguration()
	if !config.MigrationEnabled {
		fail(http.StatusServiceUnavailable, "The account migration feature is disabled.")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		fail(http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	if !googleCredentialsConfigured(config) {
		fail(http.StatusServiceUnavailable, "Google Workspace credentials are not configured.")
		return
	}
	units, err := p.listGoogleOrgUnits(keycloakMigrationGoogleServiceAccountKey, config.KeycloakMigrationGoogleAdminEmail)
	if err != nil {
		p.reportError("Could not list Google org units for the admin dashboard", "error", err)
		fail(http.StatusBadGateway, "Could not list Google organization units. Check the server log for details.")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"org_units": googleOrgUnitOptions(units)})
}

// dashboardStatus reports local configuration state only; it never calls
// Keycloak or Google.
func (p *Plugin) dashboardStatus(context.Context) []dashboard.StatusItem {
	config := p.getConfiguration()
	keycloakNeeded := config.KeycloakEnabled || config.MigrationEnabled || config.InternationalStudents_OnOffBool
	credentials := func(label string, configured, needed bool) dashboard.StatusItem {
		switch {
		case configured:
			return dashboard.StatusItem{Label: label, Value: "Configured", Level: dashboard.LevelOK}
		case needed:
			return dashboard.StatusItem{Label: label, Value: "Not configured", Level: dashboard.LevelWarning, Detail: "Required by an enabled feature."}
		}
		return dashboard.StatusItem{Label: label, Value: "Not configured", Level: dashboard.LevelInfo}
	}
	auditLevel := dashboard.StatusItem{Label: "Audit level", Value: "None", Level: dashboard.LevelOff}
	if reporting.AuditLevelEnabled(config.AuditLevel) {
		auditLevel = dashboard.StatusItem{Label: "Audit level", Value: "All actions", Level: dashboard.LevelOK}
		if config.AuditChannelID == "" {
			auditLevel.Level, auditLevel.Detail = dashboard.LevelWarning, "No audit channel is configured."
		}
	}
	return []dashboard.StatusItem{
		p.configState.StatusItem(),
		dashboard.Feature("Keycloak management", config.KeycloakEnabled),
		dashboard.Feature("International account creation", config.KeycloakAllowInternationalCreation),
		dashboard.Feature("Account migration", config.MigrationEnabled),
		dashboard.Feature("International student onboarding", config.InternationalStudents_OnOffBool),
		dashboard.Feature("/force_sync_internationals", config.InternationalStudents_ForceSyncCommandEnabled && config.InternationalStudents_OnOffBool),
		credentials("Keycloak client credentials", config.KeycloakClientID != "" && config.KeycloakClientSecret != "", keycloakNeeded),
		credentials("Google Workspace credentials", googleCredentialsConfigured(config), config.MigrationEnabled),
		dashboard.Channel("Error channel", config.ErrorChannelID),
		dashboard.Channel("Audit channel", config.AuditChannelID),
		auditLevel,
		dashboard.Channel("Moderation log channel", config.KeycloakModerationLogChannelID),
		{Label: "Tracked SAML users", Value: fmt.Sprintf("%d", len(config.InternationalStudents_Users)), Level: dashboard.LevelInfo},
	}
}
