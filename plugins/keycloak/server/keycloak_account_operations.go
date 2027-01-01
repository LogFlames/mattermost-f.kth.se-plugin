package main

import (
	"fmt"

	"github.com/mattermost/mattermost/server/public/model"
)

// keycloakPrecondition is an expected validation or lookup failure whose
// message is safe to show to system admins.
type keycloakPrecondition string

func (e keycloakPrecondition) Error() string { return string(e) }

func keycloakPreconditionf(format string, args ...any) error {
	return keycloakPrecondition(fmt.Sprintf(format, args...))
}

// keycloakOutcome classifies an account operation for the admin dashboard.
type keycloakOutcome int

const (
	// keycloakNotApplied means nothing changed, or every change was rolled back.
	keycloakNotApplied keycloakOutcome = iota
	keycloakApplied
	// keycloakPartial means some changes were applied or the outcome is unknown.
	keycloakPartial
)

// keycloakOperationResult is shared by /keycloak and the admin dashboard.
// Text is the slash-command response and may contain raw errors; Summary is
// safe for dashboard results and audits. Audit is the slash-command audit line.
type keycloakOperationResult struct {
	Text    string
	Summary string
	Outcome keycloakOutcome
	Audit   string
}

// keycloakPasswordResetAccount finds the account /keycloak reset-password
// targets: by Mattermost auth data, falling back to mattermostUsername.
func (p *Plugin) keycloakPasswordResetAccount(user *model.User) (*keycloakUserRepresentation, error) {
	if user.AuthData == nil || *user.AuthData == "" {
		return nil, keycloakPrecondition("Mattermost user has no authentication data; cannot find the Keycloak account.")
	}
	keycloakUser, err := p.getKeycloakUserByMattermostID(*user.AuthData)
	if err != nil {
		keycloakUser, err = p.findKeycloakUserByQuery("q", "mattermostUsername:"+user.Username, false)
	}
	if err != nil {
		return nil, fmt.Errorf("Could not find the Keycloak account for Mattermost user %s: %w", user.Username, err)
	}
	if keycloakUser == nil {
		return nil, keycloakPreconditionf("Could not find the Keycloak account for Mattermost user %s.", user.Username)
	}
	return keycloakUser, nil
}

// resetKeycloakAccountPassword sets and returns a new temporary password.
func (p *Plugin) resetKeycloakAccountPassword(keycloakUser *keycloakUserRepresentation) (string, error) {
	password, err := randomPassword(16)
	if err != nil {
		return "", fmt.Errorf("Could not generate a temporary password.")
	}
	if err = p.resetKeycloakPassword(keycloakUser, password); err != nil {
		return "", err
	}
	return password, nil
}

// keycloakLinkedAccount finds the Keycloak account linked to the user's auth data.
func (p *Plugin) keycloakLinkedAccount(user *model.User) (*keycloakUserRepresentation, error) {
	if user.AuthData == nil || *user.AuthData == "" {
		return nil, keycloakPrecondition("Mattermost user has no authentication data; cannot find the Keycloak account.")
	}
	keycloakUser, err := p.getKeycloakUserByMattermostID(*user.AuthData)
	if err != nil {
		return nil, fmt.Errorf("Could not find the Keycloak account for Mattermost user %s: %w", user.Username, err)
	}
	return keycloakUser, nil
}

// applyKeycloakBan bans or unbans the account, deactivates the Mattermost
// user on ban, and posts the moderation log.
func (p *Plugin) applyKeycloakBan(actorID string, user *model.User, keycloakUser *keycloakUserRepresentation, ban bool, reason string) keycloakOperationResult {
	if err := p.updateKeycloakAccountBan(keycloakUser, ban, reason); err != nil {
		return keycloakOperationResult{Text: err.Error(), Outcome: keycloakPartial,
			Summary: "Could not update the Keycloak ban state; its outcome is unknown. Generate a new preview to check the current state."}
	}
	result := keycloakOperationResult{Outcome: keycloakApplied}
	deactivationFailed := false
	if ban {
		if appErr := p.API.UpdateUserActive(user.Id, false); appErr != nil {
			deactivationFailed = true
			result.Outcome = keycloakPartial
			result.Text = fmt.Sprintf("The Keycloak account for @%s was banned, but Mattermost deactivation failed or was incomplete: %s. Retry the ban command.", user.Username, appErr.Error())
			result.Summary = fmt.Sprintf("The Keycloak account for @%s was banned, but Mattermost deactivation failed or was incomplete. Retry the ban.", user.Username)
		} else {
			result.Text = fmt.Sprintf("Banned the Keycloak account and deactivated the Mattermost account for @%s.", user.Username)
			result.Summary = result.Text
		}
	} else {
		result.Text = fmt.Sprintf("Unbanned the Keycloak account for @%s. Their Mattermost account was not reactivated.", user.Username)
		result.Summary = result.Text
	}
	if err := p.logKeycloakModerationDecision(actorID, user.Username, ban, reason); err != nil {
		p.reportError("Could not post Keycloak moderation log", "user_id", actorID, "error", err)
		result.Text += "\n\nCould not post the moderation log. Check the server logs for details."
		result.Summary += " Could not post the moderation log."
		result.Outcome = keycloakPartial
	}
	result.Audit = fmt.Sprintf("Keycloak moderation by user `%s` for user `%s`: ban=%t, Mattermost deactivation failed=%t.", actorID, user.Id, ban, deactivationFailed)
	return result
}

// keycloakLoginMethodPlan is a verified /keycloak set-login-method target.
type keycloakLoginMethodPlan struct {
	user         *model.User
	authData     string
	target       string
	keycloakUser *keycloakUserRepresentation
}

// planKeycloakLoginMethod verifies that the Mattermost, Keycloak, and Google
// accounts share the same authentication ID. It has no side effects.
func (p *Plugin) planKeycloakLoginMethod(user *model.User, target string) (*keycloakLoginMethodPlan, error) {
	switch user.AuthService {
	case model.ServiceOpenid, model.UserAuthServiceSaml:
	default:
		return nil, keycloakPrecondition("Mattermost user is not authenticated with Google/OpenID or Keycloak/SAML.")
	}
	if user.AuthData == nil || *user.AuthData == "" {
		return nil, keycloakPrecondition("Mattermost user has no authentication data.")
	}
	authData := *user.AuthData
	keycloakUser, err := p.getKeycloakUserByMattermostID(authData)
	if err != nil {
		return nil, fmt.Errorf("Could not find the Keycloak account for @%s: %w", user.Username, err)
	}
	if keycloakMigrationAttribute(keycloakUser, "mattermostID") != authData {
		return nil, keycloakPrecondition("Keycloak mattermostID does not match the Mattermost authentication data.")
	}
	configuration := p.getConfiguration()
	googleUser, err := p.getGoogleUser(keycloakMigrationGoogleServiceAccountKey, configuration.KeycloakMigrationGoogleAdminEmail, authData)
	if err != nil {
		return nil, fmt.Errorf("Could not find the Google account for @%s: %w", user.Username, err)
	}
	if googleUser.ID != authData {
		return nil, keycloakPrecondition("Google account ID does not match the Mattermost authentication data.")
	}
	return &keycloakLoginMethodPlan{user: user, authData: authData, target: target, keycloakUser: keycloakUser}, nil
}

// applyKeycloakLoginMethod switches the Mattermost auth service and the
// Keycloak login permission, rolling back the first change if the second fails.
func (p *Plugin) applyKeycloakLoginMethod(actorID string, plan *keycloakLoginMethodPlan) keycloakOperationResult {
	user, keycloakUser, target, authData := plan.user, plan.keycloakUser, plan.target, plan.authData
	allowKeycloak := target == model.UserAuthServiceSaml
	previousService := user.AuthService
	previousPermission, hadPermission := keycloakUser.Attributes["allowMattermostLogin"]
	failed := func(text, summary string) keycloakOperationResult {
		return keycloakOperationResult{Text: text, Summary: summary, Outcome: keycloakNotApplied}
	}
	partial := func(text, summary string) keycloakOperationResult {
		return keycloakOperationResult{Text: text, Summary: summary, Outcome: keycloakPartial}
	}
	if allowKeycloak {
		if err := p.updateKeycloakMattermostLogin(keycloakUser, true); err != nil {
			return partial(fmt.Sprintf("Could not enable Keycloak Mattermost login; Mattermost authentication was not changed: %v", err),
				"Could not enable Keycloak Mattermost login, or the outcome is unknown. Mattermost authentication was not changed.")
		}
	}
	if user.AuthService != target {
		if err := p.updateMattermostIdentity(user, target, authData); err != nil {
			if !allowKeycloak {
				return failed(fmt.Sprintf("Mattermost authentication was not changed; Keycloak Mattermost login was not changed: %v", err),
					"Could not change Mattermost authentication. Nothing was changed.")
			}
			if rollbackErr := p.writeKeycloakMattermostLogin(keycloakUser, previousPermission, hadPermission); rollbackErr != nil {
				return partial(fmt.Sprintf("Keycloak Mattermost login was enabled, but %v; restoring the previous Keycloak permission failed: %v", err, rollbackErr),
					"Keycloak Mattermost login was enabled, but Mattermost authentication could not be changed and restoring the previous Keycloak permission failed.")
			}
			return failed(fmt.Sprintf("Could not change Mattermost authentication: %v. The previous Keycloak login permission was restored.", err),
				"Could not change Mattermost authentication. The previous Keycloak login permission was restored.")
		}
	}
	if !allowKeycloak {
		if err := p.updateKeycloakMattermostLogin(keycloakUser, false); err != nil {
			if previousService == target {
				return partial(fmt.Sprintf("Mattermost authentication is set to Google/OpenID, but Keycloak Mattermost login permission could not be disabled: %v", err),
					"Mattermost authentication is Google/OpenID, but disabling Keycloak Mattermost login failed or its outcome is unknown.")
			}
			if rollbackErr := p.updateMattermostIdentity(user, previousService, authData); rollbackErr != nil {
				return partial(fmt.Sprintf("Mattermost authentication was set to Google/OpenID, but Keycloak login permission could not be disabled: %v. Restoring the previous Mattermost authentication failed: %v", err, rollbackErr),
					"Mattermost authentication was set to Google/OpenID, but disabling Keycloak Mattermost login failed and restoring the previous Mattermost authentication failed.")
			}
			return partial(fmt.Sprintf("Could not disable Keycloak Mattermost login: %v. The previous Mattermost authentication was restored.", err),
				"Could not disable Keycloak Mattermost login, or its outcome is unknown. The previous Mattermost authentication was restored.")
		}
	}
	result := keycloakOperationResult{Outcome: keycloakApplied,
		Audit: fmt.Sprintf("User `%s` set user `%s` login method to `%s`.", actorID, user.Id, target)}
	if allowKeycloak {
		result.Text = fmt.Sprintf("Set @%s to Keycloak/SAML authentication and enabled Keycloak Mattermost login.", user.Username)
	} else {
		result.Text = fmt.Sprintf("Set @%s to Google/OpenID authentication and disabled Keycloak Mattermost login.", user.Username)
	}
	result.Summary = result.Text
	return result
}

// keycloakDeletionPlan is a verified /keycloak delete-user target.
type keycloakDeletionPlan struct {
	// user is nil when deleting by e-mail without deactivation.
	user                    *model.User
	attribute, value, label string
	deactivate              bool
	account                 *keycloakUserRepresentation
}

// planKeycloakDeletion resolves the unique Keycloak account to delete by
// mattermostEmail (mode by-email) or the user's auth data (mode by-authdata).
// It has no side effects.
func (p *Plugin) planKeycloakDeletion(mode, reference string, deactivate bool) (*keycloakDeletionPlan, error) {
	plan := &keycloakDeletionPlan{deactivate: deactivate}
	switch mode {
	case "by-email":
		if err := validateKeycloakEmail(reference); err != nil {
			return nil, keycloakPrecondition(err.Error())
		}
		plan.attribute, plan.value, plan.label = "mattermostEmail", reference, reference
		if deactivate {
			user, appErr := p.API.GetUserByEmail(reference)
			if appErr != nil {
				return nil, fmt.Errorf("Could not find Mattermost user by email %q; no account was deleted: %s", reference, appErr.Error())
			}
			if user == nil || user.Id == "" {
				return nil, keycloakPreconditionf("Mattermost user for email %q was not found; no account was deleted.", reference)
			}
			plan.user = user
		}
	case "by-authdata":
		user, err := p.migrationMattermostUser(reference)
		if err != nil {
			return nil, err
		}
		if user.AuthData == nil || *user.AuthData == "" {
			return nil, keycloakPrecondition("Mattermost user has no authentication data; cannot find the Keycloak account.")
		}
		plan.user = user
		plan.attribute, plan.value, plan.label = "mattermostID", *user.AuthData, "@"+user.Username
	default:
		return nil, fmt.Errorf("unknown Keycloak deletion mode %q", mode)
	}
	account, err := p.getKeycloakUserByQueryWithUniqueness("q", plan.attribute+":"+plan.value, false, true)
	if err != nil {
		return nil, fmt.Errorf("Could not find a unique Keycloak account for %s: %w", plan.label, err)
	}
	if account.ID == "" || keycloakMigrationAttribute(account, plan.attribute) != plan.value {
		return nil, keycloakPreconditionf("Keycloak account ID or %s is missing or does not match; no account was deleted.", plan.attribute)
	}
	plan.account = account
	return plan, nil
}

// applyKeycloakDeletion permanently deletes the planned Keycloak account and
// optionally deactivates the Mattermost user afterwards.
func (p *Plugin) applyKeycloakDeletion(actorID string, plan *keycloakDeletionPlan) keycloakOperationResult {
	user, account := plan.user, plan.account
	if err := p.deleteKeycloakUser(account.ID); err != nil {
		return keycloakOperationResult{Outcome: keycloakPartial,
			Text:    fmt.Sprintf("Could not confirm deletion of the Keycloak account for %s: %v. Mattermost deactivation was not attempted.", plan.label, err),
			Summary: fmt.Sprintf("Could not confirm deletion of the Keycloak account for %s; its outcome is unknown. Mattermost deactivation was not attempted.", plan.label)}
	}
	if plan.deactivate {
		if appErr := p.API.UpdateUserActive(user.Id, false); appErr != nil {
			return keycloakOperationResult{Outcome: keycloakPartial,
				Audit:   fmt.Sprintf("User `%s` deleted Keycloak account `%s`, but Mattermost deactivation failed.", actorID, account.ID),
				Text:    fmt.Sprintf("Deleted the Keycloak account for @%s, but Mattermost deactivation failed or was incomplete: %s. Deactivate the Mattermost user separately.", user.Username, appErr.Error()),
				Summary: fmt.Sprintf("Deleted the Keycloak account for @%s, but Mattermost deactivation failed or was incomplete. Deactivate the Mattermost user separately.", user.Username)}
		}
	}
	result := keycloakOperationResult{Outcome: keycloakApplied,
		Audit: fmt.Sprintf("User `%s` deleted Keycloak account `%s`; Mattermost deactivation requested=%t.", actorID, account.ID, plan.deactivate)}
	if plan.deactivate {
		result.Text = fmt.Sprintf("Deleted the Keycloak account and deactivated the Mattermost account for @%s.", user.Username)
	} else {
		result.Text = fmt.Sprintf("Deleted the Keycloak account for %s. The Mattermost account was not deactivated.", plan.label)
		if user == nil {
			result.Text += " A user relying on Keycloak/SAML can no longer log in through Keycloak."
		} else if user.AuthService == model.UserAuthServiceSaml {
			result.Text += " The user can no longer log in through Keycloak/SAML."
		}
	}
	result.Summary = result.Text
	return result
}
