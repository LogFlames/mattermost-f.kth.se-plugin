package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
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
		keys := googleOrgUnitKeys(units)
		for i, key := range keys {
			for _, unit := range units {
				resolved, resolveErr := resolveGoogleOrgUnitKey(units, "external", key)
				if resolveErr == nil && resolved == unit {
					keys[i] = key + " = " + unit
					break
				}
				resolved, resolveErr = resolveGoogleOrgUnitKey(units, "kth", key)
				if resolveErr == nil && resolved == unit {
					keys[i] = key + " = " + unit
					break
				}
			}
		}
		response.Text = strings.Join(keys, "\n")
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
	if user.AuthData == nil || *user.AuthData == "" {
		response.Text = "Mattermost user has no authentication data; cannot find the Keycloak account."
		return response, nil
	}
	if user.AuthService != model.UserAuthServiceSaml {
		response.Text = "Mattermost user is not currently authenticated with SAML/Keycloak."
		return response, nil
	}
	if !regexp.MustCompile(`^keycloak[0-9]+$`).MatchString(*user.AuthData) {
		response.Text = fmt.Sprintf("Mattermost auth data %q is not in the expected Keycloak ID format.", *user.AuthData)
		return response, nil
	}
	keycloakUser, err := p.getKeycloakUserByMattermostID(*user.AuthData)
	if err != nil {
		response.Text = fmt.Sprintf("Could not find the Keycloak account for Mattermost user %s: %v", user.Username, err)
		return response, nil
	}

	var googleUser *googleDirectoryUser
	var password string
	if keycloakMigrationAttributeIsTrue(keycloakUser, "accountMigrated") {
		response.Text = "Keycloak account is already marked as migrated."
		return response, nil
	}
	if keycloakMigrationAttribute(keycloakUser, "mattermostEmail") != "" {
		response.Text = "Keycloak account already has a Mattermost email migration attribute."
		return response, nil
	}
	switch fields[2] {
	case "create-kth":
		password, err = randomPassword(16)
		if err != nil {
			response.Text = "Could not generate a temporary password."
			return response, nil
		}
		configuration := p.getConfiguration()
		units, resolveErr := p.listGoogleOrgUnits(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail)
		if resolveErr != nil {
			response.Text = resolveErr.Error()
			return response, nil
		}
		orgUnit, resolveErr := resolveGoogleOrgUnitKey(units, "kth", fields[5])
		if resolveErr != nil {
			response.Text = resolveErr.Error()
			return response, nil
		}
		googleEmail := fmt.Sprintf("%s@fysiksektionen.se", fields[4])
		googleUser, err = p.createGoogleUser(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, googleEmail, keycloakUser.FirstName, keycloakUser.LastName, orgUnit, password, keycloakUser.Email)
	case "create-external":
		if err = validateFysiksektionenEmail(fields[4]); err != nil {
			response.Text = err.Error()
			return response, nil
		}
		password, err = randomPassword(16)
		if err != nil {
			response.Text = "Could not generate a temporary password."
			return response, nil
		}
		configuration := p.getConfiguration()
		units, err := p.listGoogleOrgUnits(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail)
		if err != nil {
			response.Text = err.Error()
			return response, nil
		}
		orgUnit, err := resolveGoogleOrgUnitKey(units, "external", fields[5])
		if err != nil {
			response.Text = err.Error()
			return response, nil
		}
		googleUser, err = p.createGoogleUser(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, fields[4], keycloakUser.FirstName, keycloakUser.LastName, orgUnit, password, keycloakUser.Email)
	case "bind":
		if err = validateFysiksektionenEmail(fields[4]); err != nil {
			response.Text = err.Error()
			return response, nil
		}
		configuration := p.getConfiguration()
		googleUser, err = p.getGoogleUser(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, fields[4])
		if err != nil {
			err = fmt.Errorf("Google account %q does not exist; use create-kth or create-external first", fields[4])
		}
	default:
		response.Text = keycloakMigrateUsage["migrate-to-google"]
		return response, nil
	}
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if fields[2] == "bind" {
		configuration := p.getConfiguration()
		alternativeEmail := alternativeGoogleEmail(fields[4], keycloakUser.Email)
		if alternativeEmail != "" {
			if err = p.updateGoogleUserAlternativeEmail(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, googleUser.ID, alternativeEmail); err != nil {
				response.Text = err.Error()
				return response, nil
			}
		}
	}
	if err = p.checkGoogleMigrationConflicts(user, googleUser.ID); err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if err = p.checkKeycloakMigrationConflicts(googleUser.ID, googleUser.PrimaryEmail, keycloakUser.ID); err != nil {
		response.Text = err.Error()
		return response, nil
	}
	previousKeycloakUser := *keycloakUser
	previousKeycloakUser.Attributes = maps.Clone(keycloakUser.Attributes)
	if err = p.updateKeycloakMigrationProfile(keycloakUser, true, *user.AuthData, googleUser.ID, googleUser.PrimaryEmail, false, keepKeycloakLogin, keycloakUser.FirstName, keycloakUser.LastName, keycloakUser.Email, keycloakUser.Username, googleUsername(googleUser.PrimaryEmail)); err != nil {
		response.Text = err.Error()
		return response, nil
	}
	targetService := model.ServiceOpenid
	if keepKeycloakLogin {
		targetService = model.UserAuthServiceSaml
	}
	if err = p.updateMattermostIdentity(user, targetService, googleUser.ID); err != nil {
		p.audit(fmt.Sprintf("Migration to Google by user `%s` for user `%s` was incomplete after external account changes.", args.UserId, user.Id))
		if rollbackErr := p.writeKeycloakMigrationProfile(&previousKeycloakUser); rollbackErr != nil {
			response.Text = fmt.Sprintf("Keycloak migration profile was updated, but %v; restoring the previous Keycloak profile failed: %v", err, rollbackErr)
		} else {
			response.Text = fmt.Sprintf("Could not update Mattermost authentication: %v. The previous Keycloak profile was restored; the Google account may already have been created or updated.", err)
		}
		if password != "" && fields[2] == "create-external" {
			response.Text += fmt.Sprintf("\n\nTemporary Google password: `%s`", password)
		}
		return response, nil
	}
	if fields[2] == "create-kth" || fields[2] == "create-external" || fields[2] == "bind" {
		p.notifyMigrationInitiator(args.UserId, user.Username, googleUser.PrimaryEmail, keycloakUser.Email, password, fields[2], keepKeycloakLogin)
	}
	response.Text = fmt.Sprintf("Migrated @%s to Google account %s with Google ID %s. %s", user.Username, googleUser.PrimaryEmail, googleUser.ID, keycloakLoginPermissionMessage(keepKeycloakLogin))
	p.audit(fmt.Sprintf("User `%s` migrated user `%s` to Google (method `%s`).", args.UserId, user.Id, fields[2]))
	if password != "" && fields[2] == "create-external" {
		response.Text += fmt.Sprintf("\n\nTemporary Google password: `%s`", password)
	}
	return response, nil
}

func (p *Plugin) unmigrateKeycloakUserFromGoogle(args *model.CommandArgs, reference string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	user, err := p.activeMigrationMattermostUser(reference)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if user.AuthService != model.ServiceOpenid && user.AuthService != model.UserAuthServiceSaml {
		response.Text = "Mattermost user is not currently authenticated with Google/OpenID or Keycloak/SAML."
		return response, nil
	}
	if user.AuthData == nil || *user.AuthData == "" {
		response.Text = "Mattermost user has no Google authentication data."
		return response, nil
	}

	keycloakUser, err := p.getKeycloakUserByMattermostID(*user.AuthData)
	if err != nil {
		response.Text = fmt.Sprintf("Could not find the Keycloak migration account for Mattermost user %s: %v", user.Username, err)
		return response, nil
	}
	if !keycloakMigrationAttributeIsTrue(keycloakUser, "accountMigrated") {
		response.Text = "Keycloak account is not marked as migrated."
		return response, nil
	}
	if keycloakMigrationAttribute(keycloakUser, "mattermostID") != *user.AuthData {
		response.Text = "Google account ID does not match the Keycloak migration mattermostID attribute."
		return response, nil
	}
	oldMattermostID := keycloakMigrationAttribute(keycloakUser, "migratedFromID")
	if !regexp.MustCompile(`^keycloak[0-9]+$`).MatchString(oldMattermostID) {
		response.Text = "Keycloak account is missing or has invalid migratedFromID migration data."
		return response, nil
	}
	oldMattermostUsername := keycloakMigrationAttribute(keycloakUser, "migratedFromUsername")
	if oldMattermostUsername == "" {
		response.Text = "Keycloak account is missing migratedFromUsername migration data."
		return response, nil
	}

	if err = p.updateKeycloakMigrationProfile(keycloakUser, false, "", oldMattermostID, "", true, true, keycloakUser.FirstName, keycloakUser.LastName, keycloakUser.Email, "", oldMattermostUsername); err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if err = p.updateMattermostIdentity(user, model.UserAuthServiceSaml, oldMattermostID); err != nil {
		p.audit(fmt.Sprintf("Unmigration by user `%s` for user `%s` was incomplete after the Keycloak profile changed.", args.UserId, user.Id))
		response.Text = fmt.Sprintf("Keycloak migration profile was restored, but %v", err)
		return response, nil
	}
	response.Text = fmt.Sprintf("Unmigrated @%s back to Keycloak account %s.", user.Username, keycloakUser.Username)
	p.audit(fmt.Sprintf("User `%s` unmigrated user `%s` to Keycloak.", args.UserId, user.Id))
	return response, nil
}

func (p *Plugin) prepMattermostUserFromGoogle(googleEmail string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	if err := validateFysiksektionenEmail(googleEmail); err != nil {
		response.Text = err.Error()
		return response, nil
	}
	configuration := p.getConfiguration()
	googleUser, err := p.getGoogleUser(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, googleEmail)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if googleUser.PrimaryEmail == "" || googleUser.ID == "" {
		response.Text = "Google account response is missing an account ID or primary e-mail."
		return response, nil
	}

	existing, appErr := p.API.GetUserByEmail(googleUser.PrimaryEmail)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		response.Text = fmt.Sprintf("Could not check for an existing Mattermost user by e-mail: %s", appErr.Error())
		return response, nil
	}
	if existing != nil {
		response.Text = fmt.Sprintf("Mattermost user @%s already exists for Google account %s; no account was created.", existing.Username, googleUser.PrimaryEmail)
		return response, nil
	}

	username := googleUsername(googleUser.PrimaryEmail)
	existing, appErr = p.API.GetUserByUsername(username)
	if appErr != nil && appErr.StatusCode != http.StatusNotFound {
		response.Text = fmt.Sprintf("Could not check for an existing Mattermost username: %s", appErr.Error())
		return response, nil
	}
	if existing != nil {
		response.Text = fmt.Sprintf("Mattermost username @%s is already in use by another account; no account was created.", username)
		return response, nil
	}

	page := 0
	for {
		users, getErr := p.API.GetUsers(&model.UserGetOptions{Page: page, PerPage: 200})
		if getErr != nil {
			response.Text = fmt.Sprintf("Could not check Mattermost accounts for Google ID conflicts: %s", getErr.Error())
			return response, nil
		}
		for _, candidate := range users {
			if candidate != nil && candidate.AuthData != nil &&
				(*candidate.AuthData == googleUser.ID ||
					(candidate.AuthService == model.ServiceOpenid && *candidate.AuthData == bannedAuthDataPrefix+googleUser.ID)) {
				response.Text = fmt.Sprintf("Mattermost user @%s already uses Google account ID %s; no account was created.", candidate.Username, googleUser.ID)
				return response, nil
			}
		}
		if len(users) < 200 {
			break
		}
		page++
	}

	newUser := &model.User{
		Username:    username,
		Email:       googleUser.PrimaryEmail,
		FirstName:   googleUser.Name.GivenName,
		LastName:    googleUser.Name.FamilyName,
		AuthService: model.ServiceOpenid,
		AuthData:    model.NewPointer(googleUser.ID),
	}
	created, appErr := p.API.CreateUser(newUser)
	if appErr != nil {
		response.Text = fmt.Sprintf("Could not create Mattermost user for Google account %s: %s", googleUser.PrimaryEmail, appErr.Error())
		return response, nil
	}
	if created == nil {
		response.Text = "Mattermost did not return the newly created user."
		return response, nil
	}
	response.Text = fmt.Sprintf("Created Mattermost user @%s for Google account %s with Google ID %s.", created.Username, googleUser.PrimaryEmail, googleUser.ID)
	return response, nil
}

func (p *Plugin) migrateGoogleUserToKeycloak(args *model.CommandArgs, fields []string) (*model.CommandResponse, *model.AppError) {
	response := &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral}
	if len(fields) < 3 {
		response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage["migrate-to-keycloak"], "migrate-to-keycloak")
		return response, nil
	}
	if len(fields) == 3 {
		usageKey := "migrate-to-keycloak " + fields[2]
		if usage := keycloakMigrateUsage[usageKey]; usage != "" {
			response.Text = keycloakUsageWithDescriptions(usage, usageKey)
			return response, nil
		}
		response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage["migrate-to-keycloak"], "migrate-to-keycloak")
		return response, nil
	}
	if fields[2] == "prep" {
		if len(fields) != 4 {
			response.Text = keycloakUsageWithDescriptions(
				keycloakMigrateUsage["migrate-to-keycloak prep"],
				"migrate-to-keycloak prep",
			)
			return response, nil
		}
		return p.prepMattermostUserFromGoogle(fields[3])
	}
	if len(fields) < 4 {
		response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage["migrate-to-keycloak"], "migrate-to-keycloak")
		return response, nil
	}
	user, err := p.activeMigrationMattermostUser(fields[3])
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if user.AuthService != model.ServiceOpenid {
		response.Text = "Mattermost user is not currently authenticated with Google/OpenID."
		return response, nil
	}
	if user.AuthData == nil || *user.AuthData == "" {
		response.Text = "Mattermost user has no Google Auth Data; cannot migrate to Keycloak."
		return response, nil
	}
	configuration := p.getConfiguration()
	googleUser, err := p.getGoogleUser(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, *user.AuthData)
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if googleUser.ID != *user.AuthData {
		response.Text = "Google account ID does not match the Mattermost Google auth data."
		return response, nil
	}
	if fields[2] == "create" || fields[2] == "bind" {
		if err = p.checkGoogleMigrationConflicts(user, googleUser.ID); err != nil {
			response.Text = err.Error()
			return response, nil
		}
	}
	keycloakEmail := ""
	if fields[2] != "update" {
		if len(fields) != 5 {
			usageKey := "migrate-to-keycloak " + fields[2]
			response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage[usageKey], usageKey)
			return response, nil
		}
		keycloakEmail = fields[4]
	}
	var keycloakUser *keycloakUserRepresentation
	migrationPassword := ""
	switch fields[2] {
	case "create":
		if len(fields) != 5 {
			response.Text = keycloakUsageWithDescriptions(keycloakMigrateUsage["migrate-to-keycloak create"], "migrate-to-keycloak create")
			return response, nil
		}
		if err = validateKeycloakEmail(keycloakEmail); err == nil {
			err = p.checkGoogleMigrationKeycloakConflicts(googleUser.ID, googleUser.PrimaryEmail)
		}
		if err == nil {
			migrationPassword, err = randomPassword(16)
			if err == nil {
				err = p.createKeycloakMigrationUser(keycloakEmail, migrationPassword, googleUser.Name.GivenName, googleUser.Name.FamilyName, user.Username)
			}
		}
		if err == nil {
			keycloakUser, err = p.getKeycloakUser(keycloakEmail)
		}
	case "bind":
		if len(fields) != 5 {
			response.Text = keycloakUsageWithDescriptions(
				keycloakMigrateUsage["migrate-to-keycloak "+fields[2]],
				"migrate-to-keycloak "+fields[2],
			)
			return response, nil
		}
		keycloakUser, err = p.getKeycloakUser(keycloakEmail)
		if err != nil {
			err = fmt.Errorf("Keycloak account %q does not exist", keycloakEmail)
		}
		if err == nil {
			if keycloakMigrationAttributeIsTrue(keycloakUser, "accountMigrated") {
				err = fmt.Errorf("Keycloak account is already marked as migrated; use update instead")
			} else if keycloakMigrationAttribute(keycloakUser, "mattermostEmail") != "" {
				err = fmt.Errorf("Keycloak account already has a Mattermost email migration attribute")
			} else if err = p.checkGoogleMigrationKeycloakConflicts(googleUser.ID, googleUser.PrimaryEmail, keycloakUser.ID); err == nil {
				oldMattermostID := keycloakMigrationAttribute(keycloakUser, "mattermostID")
				if !regexp.MustCompile(`^keycloak[0-9]+$`).MatchString(oldMattermostID) {
					err = fmt.Errorf("Keycloak account is missing or has invalid mattermostID migration data")
				}
			}
		}
	case "update":
		if len(fields) != 4 {
			response.Text = keycloakUsageWithDescriptions(
				keycloakMigrateUsage["migrate-to-keycloak update"],
				"migrate-to-keycloak update",
			)
			return response, nil
		}
		keycloakUser, err = p.findKeycloakUserByQuery("q", "mattermostID:"+googleUser.ID, false)
		if err != nil {
			err = fmt.Errorf("Could not find the Keycloak migration account for Google ID %q: %w", googleUser.ID, err)
		} else if keycloakUser == nil {
			err = fmt.Errorf("Could not find the Keycloak migration account for Google ID %q", googleUser.ID)
		}
		if err == nil {
			if !keycloakMigrationAttributeIsTrue(keycloakUser, "accountMigrated") {
				err = fmt.Errorf("Keycloak account has not been marked as migrated; use create or bind before update")
			} else if keycloakMigrationAttribute(keycloakUser, "mattermostID") != googleUser.ID {
				err = fmt.Errorf("Google account ID does not match the Keycloak migration mattermostID attribute")
			}
		}
	default:
		response.Text = keycloakMigrateUsage["migrate-to-keycloak"]
		return response, nil
	}
	if err != nil {
		response.Text = err.Error()
		return response, nil
	}
	if fields[2] == "create" {
		if err = p.updateKeycloakMigrationProfile(keycloakUser, true, "", googleUser.ID, googleUser.PrimaryEmail, false, true, googleUser.Name.GivenName, googleUser.Name.FamilyName, googleUser.PrimaryEmail, keycloakUser.Username, googleUsername(googleUser.PrimaryEmail)); err != nil {
			response.Text = err.Error()
			return response, nil
		}
	} else if fields[2] == "bind" {
		oldMattermostID := keycloakMigrationAttribute(keycloakUser, "mattermostID")
		if err = p.updateKeycloakMigrationProfile(keycloakUser, true, oldMattermostID, googleUser.ID, googleUser.PrimaryEmail, false, true, keycloakUser.FirstName, keycloakUser.LastName, keycloakUser.Email, keycloakUser.Username, googleUsername(googleUser.PrimaryEmail)); err != nil {
			response.Text = err.Error()
			return response, nil
		}
	} else {
		migratedFromUsername := keycloakMigrationAttribute(keycloakUser, "migratedFromUsername")
		if migratedFromUsername == "" {
			migratedFromUsername = keycloakUser.Username
		}
		if err = p.updateKeycloakMigrationProfile(keycloakUser, true, keycloakMigrationAttribute(keycloakUser, "migratedFromID"), googleUser.ID, googleUser.PrimaryEmail, false, true, googleUser.Name.GivenName, googleUser.Name.FamilyName, googleUser.PrimaryEmail, migratedFromUsername, googleUsername(googleUser.PrimaryEmail)); err != nil {
			response.Text = err.Error()
			return response, nil
		}
	}
	if err = p.updateMattermostIdentity(user, model.UserAuthServiceSaml, googleUser.ID); err != nil {
		p.audit(fmt.Sprintf("Migration to Keycloak by user `%s` for user `%s` was incomplete after the Keycloak profile changed.", args.UserId, user.Id))
		response.Text = fmt.Sprintf("Keycloak migration profile was updated, but %v", err)
		if migrationPassword != "" {
			response.Text += fmt.Sprintf("\n\nTemporary Keycloak password: `%s`", migrationPassword)
		}
		return response, nil
	}
	response.Text = fmt.Sprintf("Migrated @%s to Keycloak account %s. The Mattermost account now uses SAML/Keycloak authentication.", user.Username, keycloakUser.Username)
	p.audit(fmt.Sprintf("User `%s` migrated user `%s` to Keycloak (method `%s`).", args.UserId, user.Id, fields[2]))
	if fields[2] == "create" && migrationPassword != "" {
		response.Text += fmt.Sprintf("\n\nTemporary password: `%s`\nKeycloak will require this password to be changed upon first log-in.", migrationPassword)
	}
	return response, nil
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
				return fmt.Errorf("Mattermost account conflict: Google ID %q belongs to another Mattermost account", googleID)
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
		return fmt.Errorf("Keycloak account conflict: Google ID %q is already a mattermostID", googleID)
	}
	if user, err := p.findKeycloakUserByQuery("email", googleEmail, true); err != nil {
		return err
	} else if user != nil && !isAllowed(user) {
		return fmt.Errorf("Keycloak account conflict: Google e-mail %q is already a Keycloak account e-mail", googleEmail)
	}
	if user, err := p.findKeycloakUserByQuery("q", "mattermostEmail:"+googleEmail, false); err != nil {
		return err
	} else if user != nil && !isAllowed(user) {
		return fmt.Errorf("Keycloak account conflict: Google e-mail %q is already a Keycloak mattermostEmail", googleEmail)
	}
	return nil
}

func (p *Plugin) checkGoogleMigrationKeycloakConflicts(googleID, googleEmail string, allowedKeycloakUserID ...string) error {
	isAllowed := func(user *keycloakUserRepresentation) bool {
		return user != nil && len(allowedKeycloakUserID) > 0 && user.ID == allowedKeycloakUserID[0]
	}
	if user, err := p.findKeycloakUserByQuery("q", "mattermostID:"+googleID, false); err != nil {
		return err
	} else if user != nil && !isAllowed(user) {
		return fmt.Errorf("Keycloak account conflict: Google ID %q is already a mattermostID", googleID)
	}
	if user, err := p.findKeycloakUserByQuery("email", googleEmail, true); err != nil {
		return err
	} else if user != nil && !isAllowed(user) {
		return fmt.Errorf("Keycloak account conflict: Google e-mail %q is already a Keycloak account e-mail", googleEmail)
	}
	if user, err := p.findKeycloakUserByQuery("q", "mattermostEmail:"+googleEmail, false); err != nil {
		return err
	} else if user != nil && !isAllowed(user) {
		return fmt.Errorf("Keycloak account conflict: Google e-mail %q is already a Keycloak mattermostEmail", googleEmail)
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
		details, readErr := io.ReadAll(io.LimitReader(response.Body, 4096))
		if readErr != nil {
			return fmt.Errorf("Keycloak migration user endpoint returned HTTP %d (read error response: %w)", response.StatusCode, readErr)
		}
		return fmt.Errorf("Keycloak migration user endpoint returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(details)))
	}
	return nil
}

const keycloakNewUserUsage = "Usage: `/keycloak new-user <email> <temp-password> <first-name> <last-name> <mattermost-username> <international: yes/no>`"
