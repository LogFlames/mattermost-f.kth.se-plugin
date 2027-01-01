package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
)

type dashboardMigrationToKeycloak struct {
	prep      *model.User
	migration *migrationToKeycloakPlan
}

func (p *Plugin) resolveDashboardMigrationToKeycloak(input dashboard.Input) (*dashboardMigrationToKeycloak, *model.AppError) {
	mode, googleEmail, keycloakEmail := input.Param("mode"), input.Param("google_email"), input.Param("keycloak_email")
	for key := range input.Params {
		if key != "mode" && key != "google_email" && key != "keycloak_email" {
			return nil, dashboard.Error(http.StatusBadRequest, "Unexpected migration parameter.")
		}
	}
	switch mode {
	case "prep":
		if strings.TrimSpace(input.Username) != "" || keycloakEmail != "" {
			return nil, dashboard.Error(http.StatusBadRequest, "Enter only the Google account email for preparation.")
		}
		if len(googleEmail) > 254 || validateFysiksektionenEmail(googleEmail) != nil {
			return nil, dashboard.Error(http.StatusBadRequest, "Enter a valid @fysiksektionen.se Google address.")
		}
	case "create", "bind":
		if googleEmail != "" || len(keycloakEmail) > 254 || validateKeycloakEmail(keycloakEmail) != nil {
			return nil, dashboard.Error(http.StatusBadRequest, "Enter a valid Keycloak email and leave the Google email empty.")
		}
	case "update":
		if err := rejectParams(input, "google_email", "keycloak_email"); err != nil {
			return nil, err
		}
	default:
		return nil, dashboard.Error(http.StatusBadRequest, "Choose a migration mode: prep, create, bind, or update.")
	}
	if err := p.requireGoogleCredentials(); err != nil {
		return nil, err
	}
	if mode == "prep" {
		user, err := p.planMattermostUserFromGoogle(googleEmail)
		if err != nil {
			return nil, p.dashboardPlanError(input.Action, err)
		}
		return &dashboardMigrationToKeycloak{prep: user}, nil
	}
	if err := p.requireKeycloakCredentials(); err != nil {
		return nil, err
	}
	user, appErr := p.dashboardTargetUser(input.Username)
	if appErr != nil {
		return nil, appErr
	}
	plan, err := p.planMigrationToKeycloak(mode, user, keycloakEmail)
	if err != nil {
		return nil, p.dashboardPlanError(input.Action, err)
	}
	return &dashboardMigrationToKeycloak{migration: plan}, nil
}

func (target *dashboardMigrationToKeycloak) preview() *dashboard.Preview {
	if user := target.prep; user != nil {
		return &dashboard.Preview{
			Summary:  fmt.Sprintf("Create Mattermost user @%s from Google account %s.", user.Username, user.Email),
			Warnings: []string{"This prepares the Mattermost account with Google/OpenID login. It does not create a Keycloak account or switch to SAML."},
			Changes: []dashboard.Change{
				{Kind: "create_account", Username: user.Username, Channel: "Mattermost account", Before: "No account", After: user.FirstName + " " + user.LastName + " · " + user.Email},
				{Kind: "auth_data", Username: user.Username, Channel: "Mattermost Google authentication ID", After: *user.AuthData},
			},
		}
	}

	plan := target.migration
	user := plan.user
	preview := &dashboard.Preview{
		Warnings: []string{"The Google account is not changed. If the Mattermost login change fails, the Keycloak changes are kept."},
		Changes:  []dashboard.Change{},
	}
	change := func(kind, subject, before, after string) {
		if before != after {
			preview.Changes = append(preview.Changes, dashboard.Change{Kind: kind, UserID: user.Id, Username: user.Username, Channel: subject, Before: before, After: after})
		}
	}
	account := plan.account
	switch plan.mode {
	case "create":
		preview.Summary = fmt.Sprintf("Create Keycloak account %s for @%s and switch their Mattermost login to Keycloak.", plan.email, user.Username)
		preview.Warnings = append(preview.Warnings, "The temporary password is shown once after applying. It must be changed at first login.")
		change("keycloak_account", "Keycloak account", "No account", plan.email+" with a temporary password")
		account = &keycloakUserRepresentation{Username: plan.email, Email: plan.email, FirstName: plan.google.Name.GivenName, LastName: plan.google.Name.FamilyName}
	case "bind":
		preview.Summary = fmt.Sprintf("Bind @%s to existing Keycloak account %s.", user.Username, account.Username)
	case "update":
		preview.Summary = fmt.Sprintf("Synchronize Keycloak account %s for @%s and switch their Mattermost login to Keycloak.", account.Username, user.Username)
	}
	if account.ID != "" {
		change("keycloak_account", "Keycloak account", account.Username+" (ID "+account.ID+")", "Linked to @"+user.Username)
	}
	change("auth_service", "Mattermost login method", authServiceLabel(user.AuthService), authServiceLabel(model.UserAuthServiceSaml))
	change("auth_data", "Mattermost authentication ID", plan.google.ID+" (Google/OpenID)", plan.google.ID+" (retained for Keycloak/SAML)")
	profile := plan.migratedProfile(account)
	change("keycloak_username", "Keycloak username", account.Username, profile.Username)
	change("keycloak_email", "Keycloak email", account.Email, profile.Email)
	change("keycloak_first_name", "Keycloak first name", account.FirstName, profile.FirstName)
	change("keycloak_last_name", "Keycloak last name", account.LastName, profile.LastName)
	for _, key := range []string{"accountMigrated", "migratedFromID", "migratedFromUsername", "mattermostID", "mattermostEmail", "allowProfileUpdates", "allowMattermostLogin"} {
		change("keycloak_attribute", "Keycloak "+key, attributeLabel(keycloakMigrationAttribute(account, key)), attributeLabel(keycloakMigrationAttribute(&profile, key)))
	}
	return preview
}

func (p *Plugin) applyDashboardMigrationToKeycloak(ctx context.Context, actorID string, input dashboard.Input, preview *dashboard.Preview) map[string]any {
	target, appErr := p.resolveDashboardMigrationToKeycloak(input)
	if appErr != nil {
		return p.replanFailed(input.Action, appErr)
	}
	if dashboard.Fingerprint(target.preview()) != dashboard.Fingerprint(preview) {
		return p.replanFailed(input.Action, dashboard.Error(http.StatusConflict, "The migration plan changed."))
	}
	if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) {
		return keycloakDashboardFailure("Stopped because the request was canceled or migration is no longer available. Nothing was changed.")
	}
	if target.prep != nil {
		result := p.createMattermostUserFromGoogle(target.prep)
		p.reportDashboardOutcome(input.Action, target.prep, result)
		return keycloakDashboardResult(result)
	}
	plan := target.migration
	result := p.executeMigrationToKeycloak(actorID, plan)
	p.reportDashboardOutcome(input.Action, plan.user, result.keycloakOperationResult, result.password)
	response := keycloakDashboardResult(result.keycloakOperationResult)
	if result.password != "" {
		response[dashboard.SecretsResultKey] = []dashboard.Secret{{
			Label: fmt.Sprintf("Temporary Keycloak password for @%s (%s)", plan.user.Username, plan.email),
			Value: result.password,
		}}
	}
	return response
}
