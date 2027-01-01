package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/keycloak/server/migrationnotice"
	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Plugin) migrateKeycloakUserToGoogle(args *model.CommandArgs, fields []string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	if len(fields) < 3 {
		response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage["migrate-to-google"], "migrate-to-google")
		return response, nil
	}
	if fields[2] == "list-org-units" {
		if len(fields) != 3 {
			response.Text = keycloakUsageWithDescriptions(
				keycloakMigrateUsage["migrate-to-google list-org-units"],
				"migrate-to-google list-org-units",
			)
			return response, nil
		}
		configuration := p.getConfiguration()
		units, err := p.listGoogleOrgUnits(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail)
		if err != nil {
			response.Text = err.Error()
			return response, nil
		}
		lines := []string{}
		for _, option := range googleOrgUnitOptions(units) {
			line := option.Key
			if option.Unit != "" {
				line += " = " + option.Unit
			}
			lines = append(lines, line)
		}
		response.Text = strings.Join(lines, "\n")
		return response, nil
	}
	if fields[2] == "unmigrate" {
		if len(fields) != 4 {
			response.Text = keycloakUsageWithDescriptions(
				keycloakMigrateUsage["migrate-to-google unmigrate"],
				"migrate-to-google unmigrate",
			)
			return response, nil
		}
		return p.unmigrateKeycloakUserFromGoogle(args, fields[3])
	}
	if len(fields) == 3 {
		usageKey := "migrate-to-google " + fields[2]
		if usage := keycloakMigrateUsage[usageKey]; usage != "" {
			response.Text = keycloakUsageWithDescriptions(usage, usageKey)
			return response, nil
		}
		response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage["migrate-to-google"], "migrate-to-google")
		return response, nil
	}
	if fields[2] != "create-kth" && fields[2] != "create-external" && fields[2] != "bind" {
		response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage["migrate-to-google"], "migrate-to-google")
		return response, nil
	}
	usageKey := "migrate-to-google " + fields[2]
	expectedLength := 6
	if fields[2] == "bind" {
		expectedLength = 5
	}
	keepKeycloakLogin := fields[2] == "create-external"
	if len(fields) == expectedLength+1 && ((fields[2] == "create-external" && fields[len(fields)-1] == forceGoogleLoginFlag) ||
		(fields[2] != "create-external" && fields[len(fields)-1] == keepKeycloakLoginFlag)) {
		keepKeycloakLogin = !keepKeycloakLogin
		fields = fields[:len(fields)-1]
	}
	if len(fields) != expectedLength {
		response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage[usageKey], usageKey)
		return response, nil
	}
	for _, field := range fields[3:] {
		if strings.HasPrefix(field, "--") {
			response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage[usageKey], usageKey)
			return response, nil
		}
	}
	user, err := p.activeMigrationMattermostUser(fields[3])
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	orgUnitKey := ""
	if fields[2] != "bind" {
		orgUnitKey = fields[5]
	}
	plan, err := p.planGoogleMigration(fields[2], user, fields[4], orgUnitKey, keepKeycloakLogin)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	result := p.executeGoogleMigration(args.UserId, plan)
	if result.Audit != "" {
		p.audit(result.Audit)
	}
	response.Text = result.Text
	return response, nil
}

// googleMigrationPlan is a verified migrate-to-google create-kth,
// create-external, or bind target.
type googleMigrationPlan struct {
	method            string
	user              *model.User
	keycloakUser      *keycloakUserRepresentation
	googleEmail       string
	orgUnit           string
	keepKeycloakLogin bool
	// googleUser is the existing account for bind.
	googleUser *googleDirectoryUser
}

// planGoogleMigration validates a Google migration. identifier is the KTH ID
// for create-kth and the Google address otherwise; orgUnitKey is unused by
// bind. It only reads from Mattermost, Keycloak, and Google.
func (p *Plugin) planGoogleMigration(method string, user *model.User, identifier, orgUnitKey string, keepKeycloakLogin bool) (*googleMigrationPlan, error) {
	if user.AuthData == nil || *user.AuthData == "" {
		return nil, keycloakPrecondition("Mattermost user has no authentication data; cannot find the Keycloak account.")
	}
	if user.AuthService != model.UserAuthServiceSaml {
		return nil, keycloakPrecondition("Mattermost user is not currently authenticated with SAML/Keycloak.")
	}
	if !keycloakAuthDataPattern.MatchString(*user.AuthData) {
		return nil, keycloakPreconditionf("Mattermost auth data %q is not in the expected Keycloak ID format.", *user.AuthData)
	}
	keycloakUser, err := p.getKeycloakUserByMattermostID(*user.AuthData)
	if err != nil {
		return nil, fmt.Errorf("Could not find the Keycloak account for Mattermost user %s: %w", user.Username, err)
	}
	if keycloakMigrationAttributeIsTrue(keycloakUser, "accountMigrated") {
		return nil, keycloakPrecondition("Keycloak account is already marked as migrated.")
	}
	if keycloakMigrationAttribute(keycloakUser, "mattermostEmail") != "" {
		return nil, keycloakPrecondition("Keycloak account already has a Mattermost email migration attribute.")
	}
	plan := &googleMigrationPlan{method: method, user: user, keycloakUser: keycloakUser, keepKeycloakLogin: keepKeycloakLogin}
	configuration := p.getConfiguration()
	switch method {
	case "create-kth", "create-external":
		category, googleEmail := "kth", fmt.Sprintf("%s@fysiksektionen.se", identifier)
		if method == "create-external" {
			if err = validateFysiksektionenEmail(identifier); err != nil {
				return nil, keycloakPrecondition(err.Error())
			}
			category, googleEmail = "external", identifier
		}
		units, err := p.listGoogleOrgUnits(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail)
		if err != nil {
			return nil, err
		}
		orgUnit, err := resolveGoogleOrgUnitKey(units, category, orgUnitKey)
		if err != nil {
			return nil, keycloakPrecondition(err.Error())
		}
		plan.googleEmail, plan.orgUnit = googleEmail, orgUnit
	case "bind":
		if err = validateFysiksektionenEmail(identifier); err != nil {
			return nil, keycloakPrecondition(err.Error())
		}
		googleUser, err := p.getGoogleUser(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, identifier)
		if err != nil {
			return nil, keycloakPreconditionf("Google account %q does not exist; use create-kth or create-external first", identifier)
		}
		plan.googleEmail, plan.googleUser = identifier, googleUser
	default:
		return nil, fmt.Errorf("unknown Google migration method %q", method)
	}
	return plan, nil
}

// accountMigrationResult adds the generated password, which is set only
// after the Google account was created.
type accountMigrationResult struct {
	keycloakOperationResult
	password string
}

// executeGoogleMigration creates or binds the Google account, updates the
// Keycloak migration profile and Mattermost identity, and notifies the actor.
func (p *Plugin) executeGoogleMigration(actorID string, plan *googleMigrationPlan) accountMigrationResult {
	user, keycloakUser, method, keepKeycloakLogin := plan.user, plan.keycloakUser, plan.method, plan.keepKeycloakLogin
	configuration := p.getConfiguration()
	result := accountMigrationResult{}
	fail := func(text, summary string, outcome keycloakOutcome) accountMigrationResult {
		result.Text, result.Summary, result.Outcome = text, summary, outcome
		return result
	}
	googleUser := plan.googleUser
	externalChanged := keycloakNotApplied
	switch method {
	case "create-kth", "create-external":
		password, err := randomPassword(16)
		if err != nil {
			return fail("Could not generate a temporary password.", "Could not generate a temporary password. Nothing was changed.", keycloakNotApplied)
		}
		googleUser, err = p.createGoogleUser(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, plan.googleEmail, keycloakUser.FirstName, keycloakUser.LastName, plan.orgUnit, password, keycloakUser.Email)
		if err != nil {
			return fail(err.Error(), "Could not create the Google account, or its outcome is unknown. Nothing else was changed.", keycloakPartial)
		}
		result.password = password
		externalChanged = keycloakPartial
	case "bind":
		if alternativeEmail := alternativeGoogleEmail(plan.googleEmail, keycloakUser.Email); alternativeEmail != "" {
			if err := p.updateGoogleUserAlternativeEmail(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, googleUser.ID, alternativeEmail); err != nil {
				return fail(err.Error(), "Could not set the Google account's alternative e-mail, or its outcome is unknown. Nothing else was changed.", keycloakPartial)
			}
			externalChanged = keycloakPartial
		}
	}
	incomplete := "Migration stopped after the Google account was created or updated. Review the Google account before retrying."
	if externalChanged == keycloakNotApplied {
		incomplete = "Migration stopped. Nothing was changed."
	}
	if err := p.checkGoogleMigrationConflicts(user, googleUser.ID); err != nil {
		return fail(err.Error(), "A Mattermost account already uses this Google account. "+incomplete, externalChanged)
	}
	if err := p.checkKeycloakMigrationConflicts(googleUser.ID, googleUser.PrimaryEmail, keycloakUser.ID); err != nil {
		return fail(err.Error(), "Could not verify that no other Keycloak account uses this Google account. "+incomplete, externalChanged)
	}
	previousKeycloakUser := *keycloakUser
	previousKeycloakUser.Attributes = maps.Clone(keycloakUser.Attributes)
	if err := p.updateKeycloakMigrationProfile(keycloakUser, true, *user.AuthData, googleUser.ID, googleUser.PrimaryEmail, false, keepKeycloakLogin, keycloakUser.FirstName, keycloakUser.LastName, keycloakUser.Email, keycloakUser.Username, googleUsername(googleUser.PrimaryEmail)); err != nil {
		return fail(err.Error(), "Could not update the Keycloak migration profile, or its outcome is unknown. Review the Google and Keycloak accounts before retrying.", keycloakPartial)
	}
	targetService := model.ServiceOpenid
	if keepKeycloakLogin {
		targetService = model.UserAuthServiceSaml
	}
	if err := p.updateMattermostIdentity(user, targetService, googleUser.ID); err != nil {
		result.Audit = fmt.Sprintf("Migration to Google by user `%s` for user `%s` was incomplete after external account changes.", actorID, user.Id)
		summary := "Could not update Mattermost authentication. The previous Keycloak profile was restored; the Google account may already have been created or updated."
		if rollbackErr := p.writeKeycloakMigrationProfile(&previousKeycloakUser); rollbackErr != nil {
			result.Text = fmt.Sprintf("Keycloak migration profile was updated, but %v; restoring the previous Keycloak profile failed: %v", err, rollbackErr)
			summary = "Keycloak migration profile was updated, but Mattermost authentication could not be changed and restoring the previous Keycloak profile failed."
		} else {
			result.Text = fmt.Sprintf("Could not update Mattermost authentication: %v. The previous Keycloak profile was restored; the Google account may already have been created or updated.", err)
		}
		if result.password != "" && method == "create-external" {
			result.Text += fmt.Sprintf("\n\nTemporary Google password: `%s`", result.password)
		}
		result.Summary, result.Outcome = summary, keycloakPartial
		return result
	}
	p.notifyMigrationInitiator(actorID, user.Username, googleUser.PrimaryEmail, keycloakUser.Email, result.password, method, keepKeycloakLogin)
	result.Summary = fmt.Sprintf("Migrated @%s to Google account %s with Google ID %s. %s", user.Username, googleUser.PrimaryEmail, googleUser.ID, keycloakLoginPermissionMessage(keepKeycloakLogin))
	result.Text = result.Summary
	result.Audit = fmt.Sprintf("User `%s` migrated user `%s` to Google (method `%s`).", actorID, user.Id, method)
	if result.password != "" && method == "create-external" {
		result.Text += fmt.Sprintf("\n\nTemporary Google password: `%s`", result.password)
	}
	result.Outcome = keycloakApplied
	return result
}

func (p *Plugin) unmigrateKeycloakUserFromGoogle(args *model.CommandArgs, reference string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	user, err := p.activeMigrationMattermostUser(reference)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	plan, err := p.planGoogleUnmigration(user)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	result := p.executeGoogleUnmigration(args.UserId, plan)
	if result.Audit != "" {
		p.audit(result.Audit)
	}
	response.Text = result.Text
	return response, nil
}

// googleUnmigrationPlan is a verified migrate-to-google unmigrate target.
type googleUnmigrationPlan struct {
	user                                   *model.User
	keycloakUser                           *keycloakUserRepresentation
	oldMattermostID, oldMattermostUsername string
}

// planGoogleUnmigration validates the Keycloak migration data needed to
// restore the old Keycloak identity. It has no side effects.
func (p *Plugin) planGoogleUnmigration(user *model.User) (*googleUnmigrationPlan, error) {
	if user.AuthService != model.ServiceOpenid && user.AuthService != model.UserAuthServiceSaml {
		return nil, keycloakPrecondition("Mattermost user is not currently authenticated with Google/OpenID or Keycloak/SAML.")
	}
	if user.AuthData == nil || *user.AuthData == "" {
		return nil, keycloakPrecondition("Mattermost user has no Google authentication data.")
	}
	keycloakUser, err := p.getKeycloakUserByMattermostID(*user.AuthData)
	if err != nil {
		return nil, fmt.Errorf("Could not find the Keycloak migration account for Mattermost user %s: %w", user.Username, err)
	}
	if !keycloakMigrationAttributeIsTrue(keycloakUser, "accountMigrated") {
		return nil, keycloakPrecondition("Keycloak account is not marked as migrated.")
	}
	if keycloakMigrationAttribute(keycloakUser, "mattermostID") != *user.AuthData {
		return nil, keycloakPrecondition("Google account ID does not match the Keycloak migration mattermostID attribute.")
	}
	oldMattermostID := keycloakMigrationAttribute(keycloakUser, "migratedFromID")
	if !keycloakAuthDataPattern.MatchString(oldMattermostID) {
		return nil, keycloakPrecondition("Keycloak account is missing or has invalid migratedFromID migration data.")
	}
	oldMattermostUsername := keycloakMigrationAttribute(keycloakUser, "migratedFromUsername")
	if oldMattermostUsername == "" {
		return nil, keycloakPrecondition("Keycloak account is missing migratedFromUsername migration data.")
	}
	return &googleUnmigrationPlan{user: user, keycloakUser: keycloakUser, oldMattermostID: oldMattermostID, oldMattermostUsername: oldMattermostUsername}, nil
}

// executeGoogleUnmigration restores the Keycloak profile and SAML identity.
func (p *Plugin) executeGoogleUnmigration(actorID string, plan *googleUnmigrationPlan) keycloakOperationResult {
	user, keycloakUser := plan.user, plan.keycloakUser
	if err := p.updateKeycloakMigrationProfile(keycloakUser, false, "", plan.oldMattermostID, "", true, true, keycloakUser.FirstName, keycloakUser.LastName, keycloakUser.Email, "", plan.oldMattermostUsername); err != nil {
		return keycloakOperationResult{Text: err.Error(), Outcome: keycloakPartial,
			Summary: "Could not restore the Keycloak migration profile, or its outcome is unknown. Mattermost authentication was not changed."}
	}
	if err := p.updateMattermostIdentity(user, model.UserAuthServiceSaml, plan.oldMattermostID); err != nil {
		return keycloakOperationResult{Outcome: keycloakPartial,
			Audit:   fmt.Sprintf("Unmigration by user `%s` for user `%s` was incomplete after the Keycloak profile changed.", actorID, user.Id),
			Text:    fmt.Sprintf("Keycloak migration profile was restored, but %v", err),
			Summary: "The Keycloak migration profile was restored, but Mattermost authentication could not be changed."}
	}
	text := fmt.Sprintf("Unmigrated @%s back to Keycloak account %s.", user.Username, keycloakUser.Username)
	return keycloakOperationResult{Text: text, Summary: text, Outcome: keycloakApplied,
		Audit: fmt.Sprintf("User `%s` unmigrated user `%s` to Keycloak.", actorID, user.Id)}
}

func (p *Plugin) planMattermostUserFromGoogle(googleEmail string) (*model.User, error) {
	if err := validateFysiksektionenEmail(googleEmail); err != nil {
		return nil, keycloakPrecondition(err.Error())
	}
	configuration := p.getConfiguration()
	googleUser, err := p.getGoogleUser(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, googleEmail)
	if err != nil {
		return nil, err
	}
	if googleUser.PrimaryEmail == "" || googleUser.ID == "" {
		return nil, fmt.Errorf("Google account response is missing an account ID or primary e-mail")
	}

	existing, appErr := p.API.GetUserByEmail(googleUser.PrimaryEmail)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		return nil, fmt.Errorf("Could not check for an existing Mattermost user by e-mail: %w", appErr)
	}
	if existing != nil {
		return nil, keycloakPreconditionf("Mattermost user @%s already exists for Google account %s; no account was created.", existing.Username, googleUser.PrimaryEmail)
	}

	username := googleUsername(googleUser.PrimaryEmail)
	existing, appErr = p.API.GetUserByUsername(username)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		return nil, fmt.Errorf("Could not check for an existing Mattermost username: %w", appErr)
	}
	if existing != nil {
		return nil, keycloakPreconditionf("Mattermost username @%s is already in use by another account; no account was created.", username)
	}

	page := 0
	for {
		users, getErr := p.API.GetUsers(&model.UserGetOptions{Page: page, PerPage: 200})
		if getErr != nil {
			return nil, fmt.Errorf("Could not check Mattermost accounts for Google ID conflicts: %w", getErr)
		}
		for _, candidate := range users {
			if candidate != nil && candidate.AuthData != nil &&
				(*candidate.AuthData == googleUser.ID ||
					(candidate.AuthService == model.ServiceOpenid && *candidate.AuthData == bannedAuthDataPrefix+googleUser.ID)) {
				return nil, keycloakPreconditionf("Mattermost user @%s already uses Google account ID %s; no account was created.", candidate.Username, googleUser.ID)
			}
		}
		if len(users) < 200 {
			break
		}
		page++
	}

	return &model.User{
		Username:    username,
		Email:       googleUser.PrimaryEmail,
		FirstName:   googleUser.Name.GivenName,
		LastName:    googleUser.Name.FamilyName,
		AuthService: model.ServiceOpenid,
		AuthData:    model.NewPointer(googleUser.ID),
	}, nil
}

func (p *Plugin) createMattermostUserFromGoogle(newUser *model.User) keycloakOperationResult {
	created, appErr := p.API.CreateUser(newUser)
	if appErr != nil {
		return keycloakOperationResult{Outcome: keycloakPartial,
			Text:    fmt.Sprintf("Could not create Mattermost user for Google account %s: %s", newUser.Email, appErr.Error()),
			Summary: "Could not confirm Mattermost account creation. Generate a new preview before retrying."}
	}
	if created == nil {
		const message = "Mattermost did not return the newly created user."
		return keycloakOperationResult{Outcome: keycloakPartial, Text: message, Summary: message}
	}
	text := fmt.Sprintf("Created Mattermost user @%s for Google account %s with Google ID %s.", created.Username, newUser.Email, *newUser.AuthData)
	return keycloakOperationResult{Outcome: keycloakApplied, Text: text, Summary: text}
}

func (p *Plugin) migrateGoogleUserToKeycloak(args *model.CommandArgs, fields []string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	usageKey, mode, argCount := "migrate-to-keycloak", "", 0
	if len(fields) >= 3 {
		mode = fields[2]
		switch mode {
		case "prep", "update":
			argCount = 4
		case "create", "bind":
			argCount = 5
		}
		if argCount != 0 {
			usageKey += " " + mode
		}
	}
	if argCount == 0 || len(fields) != argCount {
		response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage[usageKey], usageKey)
		return response, nil
	}
	if mode == "prep" {
		user, err := p.planMattermostUserFromGoogle(fields[3])
		if err != nil {
			response.Text = err.Error()
		} else {
			response.Text = p.createMattermostUserFromGoogle(user).Text
		}
		return response, nil
	}
	user, err := p.activeMigrationMattermostUser(fields[3])
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	email := ""
	if len(fields) == 5 {
		email = fields[4]
	}
	plan, err := p.planMigrationToKeycloak(mode, user, email)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	result := p.executeMigrationToKeycloak(args.UserId, plan)
	if result.Audit != "" {
		p.audit(result.Audit)
	}
	response.Text = result.Text
	if result.password != "" {
		response.Text += fmt.Sprintf("\n\nTemporary Keycloak password: `%s`\nKeycloak will require this password to be changed upon first log-in.", result.password)
	}
	return response, nil
}

type migrationToKeycloakPlan struct {
	mode, email string
	user        *model.User
	google      *googleDirectoryUser
	account     *keycloakUserRepresentation
}

func (p *Plugin) planMigrationToKeycloak(mode string, user *model.User, email string) (*migrationToKeycloakPlan, error) {
	if user.DeleteAt != 0 || (user.AuthData != nil && strings.HasPrefix(*user.AuthData, bannedAuthDataPrefix)) {
		return nil, keycloakPrecondition("Deactivated or banned Mattermost accounts cannot be migrated.")
	}
	if user.AuthService != model.ServiceOpenid {
		return nil, keycloakPrecondition("Mattermost user is not currently authenticated with Google/OpenID.")
	}
	if user.AuthData == nil || *user.AuthData == "" {
		return nil, keycloakPrecondition("Mattermost user has no Google Auth Data; cannot migrate to Keycloak.")
	}
	config := p.getConfiguration()
	google, err := p.getGoogleUser(keycloakMigrationGoogleServiceAccountKey, config.KeycloakMigrationGoogleAdminEmail, *user.AuthData)
	if err != nil {
		return nil, err
	}
	if google.ID != *user.AuthData || google.PrimaryEmail == "" {
		return nil, keycloakPrecondition("Could not verify the Google account ID and primary email against Mattermost.")
	}
	if mode == "create" || mode == "bind" {
		if err := validateKeycloakEmail(email); err != nil {
			return nil, keycloakPrecondition(err.Error())
		}
		if err := p.checkGoogleMigrationConflicts(user, google.ID); err != nil {
			return nil, err
		}
	}
	plan := &migrationToKeycloakPlan{mode: mode, email: email, user: user, google: google}
	switch mode {
	case "create":
		err = p.checkKeycloakMigrationConflicts(google.ID, google.PrimaryEmail)
		if err == nil && !strings.EqualFold(email, google.PrimaryEmail) {
			var existing *keycloakUserRepresentation
			existing, err = p.findKeycloakUserByQuery("email", email, true)
			if err == nil && existing != nil {
				err = keycloakPreconditionf("Keycloak account %q already exists. Use bind instead.", email)
			}
		}
	case "bind":
		plan.account, err = p.getKeycloakUserByQueryWithUniqueness("email", email, true, true)
		if err != nil {
			return nil, err
		}
		switch {
		case keycloakMigrationAttributeIsTrue(plan.account, "accountMigrated"):
			return nil, keycloakPrecondition("Keycloak account is already marked as migrated; use update instead")
		case keycloakMigrationAttribute(plan.account, "mattermostEmail") != "":
			return nil, keycloakPrecondition("Keycloak account already has a Mattermost email migration attribute")
		case !keycloakAuthDataPattern.MatchString(keycloakMigrationAttribute(plan.account, "mattermostID")):
			return nil, keycloakPrecondition("Keycloak account is missing or has invalid mattermostID migration data")
		}
		err = p.checkKeycloakMigrationConflicts(google.ID, google.PrimaryEmail, plan.account.ID)
	case "update":
		plan.account, err = p.getKeycloakUserByQueryWithUniqueness("q", "mattermostID:"+google.ID, false, true)
		if err != nil {
			return nil, err
		}
		switch {
		case !keycloakMigrationAttributeIsTrue(plan.account, "accountMigrated"):
			return nil, keycloakPrecondition("Keycloak account has not been marked as migrated; use create or bind before update")
		case keycloakMigrationAttribute(plan.account, "mattermostID") != google.ID:
			return nil, keycloakPrecondition("Google account ID does not match the Keycloak migration mattermostID attribute")
		}
	default:
		return nil, keycloakPrecondition("Choose create, bind, or update.")
	}
	if err != nil {
		return nil, err
	}
	if plan.account != nil && plan.account.ID == "" {
		return nil, fmt.Errorf("Keycloak migration account response is missing its ID")
	}
	return plan, nil
}

func (plan *migrationToKeycloakPlan) migratedProfile(account *keycloakUserRepresentation) keycloakUserRepresentation {
	profile := *account
	profile.Attributes = maps.Clone(account.Attributes)
	fromID, fromUsername := "", account.Username
	firstName, lastName, email := plan.google.Name.GivenName, plan.google.Name.FamilyName, plan.google.PrimaryEmail
	switch plan.mode {
	case "bind":
		fromID = keycloakMigrationAttribute(account, "mattermostID")
		firstName, lastName, email = account.FirstName, account.LastName, account.Email
	case "update":
		fromID = keycloakMigrationAttribute(account, "migratedFromID")
		if previous := keycloakMigrationAttribute(account, "migratedFromUsername"); previous != "" {
			fromUsername = previous
		}
	}
	setKeycloakMigrationProfile(&profile, true, fromID, plan.google.ID, plan.google.PrimaryEmail, false, true, firstName, lastName, email, fromUsername, googleUsername(plan.google.PrimaryEmail))
	return profile
}

func (p *Plugin) executeMigrationToKeycloak(actorID string, plan *migrationToKeycloakPlan) accountMigrationResult {
	user, account := plan.user, plan.account
	password := ""
	failure := func(outcome keycloakOutcome, summary string, err error) accountMigrationResult {
		return accountMigrationResult{password: password, keycloakOperationResult: keycloakOperationResult{
			Outcome: outcome, Summary: summary, Text: err.Error(),
			Audit: fmt.Sprintf("Migration to Keycloak by user `%s` for user `%s` did not complete (method `%s`).", actorID, user.Id, plan.mode),
		}}
	}
	if plan.mode == "create" {
		generated, err := randomPassword(16)
		if err != nil {
			return failure(keycloakNotApplied, "Could not generate a temporary password. Nothing was changed.", err)
		}
		if err := p.createKeycloakMigrationUser(plan.email, generated, plan.google.Name.GivenName, plan.google.Name.FamilyName, user.Username); err != nil {
			return failure(keycloakPartial, "Could not confirm Keycloak account creation. Check the account before retrying.", err)
		}
		password = generated
		account, err = p.getKeycloakUserByQueryWithUniqueness("email", plan.email, true, true)
		if err != nil {
			return failure(keycloakPartial, "The Keycloak account was created, but could not be looked up for migration.", err)
		}
		if account.ID == "" {
			return failure(keycloakPartial, "The Keycloak account was created, but could not be verified for migration.", fmt.Errorf("Keycloak migration account response is missing its ID"))
		}
	}
	profile := plan.migratedProfile(account)
	if err := p.writeKeycloakMigrationProfile(&profile); err != nil {
		return failure(keycloakPartial, "Could not confirm the Keycloak profile update. Mattermost login was not changed.", err)
	}
	if err := p.updateMattermostIdentity(user, model.UserAuthServiceSaml, plan.google.ID); err != nil {
		return failure(keycloakPartial, "The Keycloak profile was updated, but the Mattermost login change could not be confirmed.",
			fmt.Errorf("Keycloak migration profile was updated, but %w", err))
	}
	text := fmt.Sprintf("Migrated @%s to Keycloak account %s. The Mattermost account now uses SAML/Keycloak authentication.", user.Username, profile.Username)
	return accountMigrationResult{password: password, keycloakOperationResult: keycloakOperationResult{
		Text: text, Summary: text, Outcome: keycloakApplied,
		Audit: fmt.Sprintf("User `%s` migrated user `%s` to Keycloak (method `%s`).", actorID, user.Id, plan.mode),
	}}
}

const (
	defaultKeycloakMigrationDMText    = "Hi @{{username}},\n\nYour Mattermost account has been migrated to Google account {{account}}. {{login_instructions}}\n\nIf you have any questions, you can DM me or get help at mattermaster@f.kth.se."
	defaultKeycloakMigrationEmailText = "Hello {{username}},\n\nYour Mattermost account has been migrated to Google account {{account}}. {{login_instructions}}\n\nIf you have any questions, reply to this e-mail or get help from mattermaster@f.kth.se."
)

func keycloakLoginPermissionMessage(allow bool) string {
	if allow {
		return "Mattermost uses Keycloak/SAML authentication and Keycloak's Mattermost login permission is enabled."
	}
	return "Mattermost uses Google/OpenID authentication and Keycloak's Mattermost login permission is disabled."
}

func keycloakMigrationNotificationTexts(configuration *configuration, googleCreationMethod string) (string, string) {
	dmText := configuration.KeycloakMigrationDMText
	emailText := configuration.KeycloakMigrationEmailText

	switch googleCreationMethod {
	case "create-kth":
		if strings.TrimSpace(configuration.KeycloakMigrationKTHDMText) != "" {
			dmText = configuration.KeycloakMigrationKTHDMText
		}
		if strings.TrimSpace(configuration.KeycloakMigrationKTHEmailText) != "" {
			emailText = configuration.KeycloakMigrationKTHEmailText
		}
	case "create-external":
		if strings.TrimSpace(configuration.KeycloakMigrationExternalDMText) != "" {
			dmText = configuration.KeycloakMigrationExternalDMText
		}
		if strings.TrimSpace(configuration.KeycloakMigrationExternalEmailText) != "" {
			emailText = configuration.KeycloakMigrationExternalEmailText
		}
	}

	if strings.TrimSpace(dmText) == "" {
		dmText = defaultKeycloakMigrationDMText
	}
	if strings.TrimSpace(emailText) == "" {
		emailText = defaultKeycloakMigrationEmailText
	}
	return dmText, emailText
}

func (p *Plugin) notifyMigrationInitiator(userID, username, googleEmail, keycloakEmail, password, googleCreationMethod string, keepKeycloakLogin bool) {
	dmText, emailText := keycloakMigrationNotificationTexts(p.getConfiguration(), googleCreationMethod)

	dm, err := p.API.GetDirectChannel(userID, p.pluginBot.UserId)
	if err != nil {
		p.reportError("Could not create migration notification direct-message channel", "user_id", userID, "error", err)
		return
	}

	root, err := p.API.CreatePost(&model.Post{
		UserId:    p.pluginBot.UserId,
		ChannelId: dm.Id,
		Message:   fmt.Sprintf("You migrated @%s to Google account %s. Their Keycloak e-mail is %s. %s Please review the attached example DM and e-mail before sending them.", username, googleEmail, keycloakEmail, keycloakLoginPermissionMessage(keepKeycloakLogin)),
	})
	if err != nil {
		p.reportError("Could not send migration notification thread", "user_id", userID, "error", err)
		return
	}

	for _, text := range []string{
		migrationnotice.Render(dmText, username, googleEmail, password, googleCreationMethod, keepKeycloakLogin),
		migrationnotice.Render(emailText, username, googleEmail, password, googleCreationMethod, keepKeycloakLogin),
	} {
		if _, appErr := p.API.CreatePost(&model.Post{
			UserId:    p.pluginBot.UserId,
			ChannelId: dm.Id,
			RootId:    root.Id,
			Message:   text,
		}); appErr != nil {
			p.reportError("Could not send migration notification direct message", "user_id", userID, "error", appErr)
		}
	}
}

func keycloakMigrationAttribute(user *keycloakUserRepresentation, name string) string {
	if user == nil || user.Attributes == nil {
		return ""
	}
	values := user.Attributes[name]
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func keycloakMigrationAttributeIsTrue(user *keycloakUserRepresentation, name string) bool {
	return strings.EqualFold(keycloakMigrationAttribute(user, name), "true")
}

func keycloakBooleanString(value bool) string {
	if value {
		return "True"
	}
	return "False"
}

func (p *Plugin) checkGoogleMigrationConflicts(user *model.User, googleID string) error {
	page := 0
	for {
		users, appErr := p.API.GetUsers(&model.UserGetOptions{Page: page, PerPage: 200})
		if appErr != nil {
			return fmt.Errorf("check Mattermost Google ID conflicts: %w", appErr)
		}
		for _, candidate := range users {
			if candidate == nil || candidate.Id == user.Id {
				continue
			}
			if candidate.AuthData != nil && *candidate.AuthData == googleID {
				return keycloakPreconditionf("Mattermost account conflict: Google ID %q belongs to another Mattermost account", googleID)
			}
		}
		if len(users) < 200 {
			break
		}
		page++
	}
	return nil
}

func (p *Plugin) checkKeycloakMigrationConflicts(googleID, googleEmail string, allowedKeycloakUserID ...string) error {
	isAllowed := func(user *keycloakUserRepresentation) bool {
		return user != nil && len(allowedKeycloakUserID) > 0 && user.ID == allowedKeycloakUserID[0]
	}
	if user, err := p.findKeycloakUserByQuery("q", "mattermostID:"+googleID, false); err != nil {
		return err
	} else if user != nil && !isAllowed(user) {
		return keycloakPreconditionf("Keycloak account conflict: Google ID %q is already a mattermostID", googleID)
	}
	if user, err := p.findKeycloakUserByQuery("email", googleEmail, true); err != nil {
		return err
	} else if user != nil && !isAllowed(user) {
		return keycloakPreconditionf("Keycloak account conflict: Google e-mail %q is already a Keycloak account e-mail", googleEmail)
	}
	if user, err := p.findKeycloakUserByQuery("q", "mattermostEmail:"+googleEmail, false); err != nil {
		return err
	} else if user != nil && !isAllowed(user) {
		return keycloakPreconditionf("Keycloak account conflict: Google e-mail %q is already a Keycloak mattermostEmail", googleEmail)
	}
	return nil
}

func (p *Plugin) createKeycloakMigrationUser(email, password, firstName, lastName, mattermostUsername string) error {
	if err := validateKeycloakEmail(email); err != nil {
		return err
	}
	configuration := p.getConfiguration()
	if configuration.KeycloakClientID == "" || configuration.KeycloakClientSecret == "" {
		return fmt.Errorf("Keycloak client credentials are not configured")
	}
	payload := keycloakNewUserRequest{
		Username:      email,
		Email:         email,
		EmailVerified: true,
		Enabled:       true,
		FirstName:     firstName,
		LastName:      lastName,
		Attributes: map[string][]string{
			"mattermostUsername":      {mattermostUsername},
			"creationMethod":          {"MattermostPluginCommand"},
			"isActuallyInternational": {"No"}, // international students should create their own accounts
			"confirmsIsInternational": {"Yes"},
			"kthProgram":              {"None"},
			"kthExpectedEndOfStudies": {"2099-12"},
			"accountType":             {"Unknown (created by Mattermost plugin)"},
			"accountMigrated":         {"False"},
		},
		Credentials: []keycloakCredential{{Type: "password", Value: password, Temporary: true}},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode Keycloak migration user: %w", err)
	}
	token, err := p.getKeycloakAccessToken(configuration.KeycloakClientID, configuration.KeycloakClientSecret)
	if err != nil {
		return err
	}
	if conflict, err := p.keycloakUserConflict(token, "email", email); err != nil {
		return err
	} else if conflict {
		return fmt.Errorf("Keycloak account conflict: the e-mail %q is already in use", email)
	}
	endpoint := fmt.Sprintf("%s/admin/realms/%s/users", keycloakURL, url.PathEscape(keycloakRealm))
	request, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("create Keycloak migration user request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if err != nil {
		return fmt.Errorf("create Keycloak migration user: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return fmt.Errorf("Keycloak migration user endpoint returned HTTP %d", response.StatusCode)
	}
	return nil
}
