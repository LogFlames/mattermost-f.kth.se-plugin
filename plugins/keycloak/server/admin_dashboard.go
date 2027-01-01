package main

import (
	"context"
	"encoding/json"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/httputil"
	"net/http"
	"slices"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path == "/admin/keycloak-account" {
		p.serveAdminKeycloakAccount(w, r)
		return
	}
	if r.URL.Path == "/admin/keycloak-org-units" {
		p.serveAdminKeycloakOrgUnits(w, r)
		return
	}
	dashboard.Handler{
		API: p.API, Actions: []string{
			internationalOnboardingAction, "keycloak_new_user", "keycloak_inspect",
			keycloakResetPasswordAction, keycloakBanAction, keycloakUnbanAction,
			keycloakLoginMethodAction, keycloakMigrateGoogleAction, keycloakMigrateKeycloakAction, keycloakDeleteAction,
		},
		Options: p.adminOptions, Build: p.buildAdminPreview, Apply: p.applyAdminPreview,
		Report: func(message string) { p.reportError("Dashboard operation failed", "detail", message) },
		Audit:  p.audit,
		Status: p.dashboardStatus,
		Lock: func(_ context.Context, input dashboard.Input) (func(), *model.AppError) {
			if !isKeycloakAccountAction(input.Action) {
				return nil, nil
			}
			p.adminActionLock.Lock()
			return p.adminActionLock.Unlock, nil
		},
		Password: func(input dashboard.Input) bool { return input.Action == "keycloak_new_user" },
		Available: func(action string) bool {
			config := p.getConfiguration()
			return (action == internationalOnboardingAction && config.InternationalStudents_OnOffBool) ||
				((action == "keycloak_new_user" || action == "keycloak_inspect") && config.KeycloakEnabled) ||
				p.keycloakAccountActionAvailable(action, config)
		},
	}.ServeHTTP(w, r)
}

func (p *Plugin) serveAdminKeycloakAccount(w http.ResponseWriter, r *http.Request) {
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
	if !config.KeycloakEnabled {
		fail(http.StatusServiceUnavailable, "The Keycloak feature is disabled.")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	var input struct {
		Username string `json:"username"`
	}
	if httputil.DecodeStrict(http.MaxBytesReader(w, r.Body, 4096), &input) != nil || strings.TrimSpace(input.Username) == "" {
		fail(http.StatusBadRequest, "Enter a Mattermost username.")
		return
	}
	username := strings.TrimSpace(input.Username)
	if !strings.HasPrefix(username, "@") {
		username = "@" + username
	}
	user, err := p.migrationMattermostUser(username)
	if err != nil {
		fail(http.StatusBadRequest, "Could not look up the Mattermost user. Check the username and try again.")
		return
	}
	if user.AuthData == nil || *user.AuthData == "" {
		fail(http.StatusConflict, "The Mattermost user has no authentication data.")
		return
	}
	match, err := p.getKeycloakUserByQueryWithUniqueness("q", "mattermostID:"+*user.AuthData, false, true)
	if err != nil || match == nil || match.ID == "" {
		fail(http.StatusBadGateway, "Could not find a unique linked Keycloak account.")
		return
	}
	profile, err := p.getKeycloakUserDetails(match.ID)
	if err != nil || profile == nil || profile.ID != match.ID || !slices.Contains(profile.Attributes["mattermostID"], *user.AuthData) {
		fail(http.StatusBadGateway, "Could not verify the linked Keycloak account.")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"username": user.Username, "auth_service": user.AuthService,
		"keycloak": map[string]string{
			"username": profile.Username, "email": profile.Email,
			"first_name": profile.FirstName, "last_name": profile.LastName,
		},
	})
}

func (p *Plugin) adminOptions(_ context.Context, userID, teamID string) (map[string]any, *model.AppError) {
	teams, err := p.API.GetTeams()
	if err != nil {
		return nil, dashboard.Error(http.StatusInternalServerError, "Could not load your teams.")
	}
	options := []map[string]any{}
	allowed := teamID == ""
	for _, team := range teams {
		if team != nil && team.DeleteAt == 0 {
			options = append(options, map[string]any{"id": team.Id, "name": team.DisplayName, "can_manage": p.API.HasPermissionToTeam(userID, team.Id, model.PermissionManageTeam)})
			allowed = allowed || team.Id == teamID
		}
	}
	if !allowed {
		return nil, dashboard.Error(http.StatusForbidden, "You do not have access to this team.")
	}
	return map[string]any{"system_admin": true, "teams": options, "channels": []any{}}, nil
}

func (p *Plugin) buildAdminPreview(ctx context.Context, userID string, input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	if isKeycloakAccountAction(input.Action) {
		return p.buildKeycloakAccountPreview(input.Action, input)
	}
	preview := &dashboard.Preview{Changes: []dashboard.Change{}, Warnings: []string{}}
	if input.Action == "keycloak_new_user" {
		if !p.API.HasPermissionTo(userID, model.PermissionManageSystem) {
			return nil, dashboard.Error(http.StatusForbidden, "Only system admins can create Keycloak accounts.")
		}
		if validateKeycloakEmail(input.Email) != nil || !model.IsValidUsername(input.Username) || strings.TrimSpace(input.FirstName) == "" || strings.TrimSpace(input.LastName) == "" {
			return nil, dashboard.Error(http.StatusBadRequest, "Enter a valid email, Mattermost username, first name, and last name.")
		}
		if err := p.checkMattermostUserConflicts(input.Email, input.Username); err != nil {
			return nil, dashboard.Error(http.StatusConflict, err.Error())
		}
		config := p.getConfiguration()
		if config.KeycloakClientID == "" || config.KeycloakClientSecret == "" {
			return nil, dashboard.Error(http.StatusBadRequest, "Configure the Keycloak client credentials in the System Console first.")
		}
		token, err := p.getKeycloakAccessToken(config.KeycloakClientID, config.KeycloakClientSecret)
		if err != nil {
			return nil, dashboard.Error(http.StatusBadGateway, "Could not authenticate with Keycloak.")
		}
		for _, field := range []struct{ name, value string }{{"email", input.Email}, {"q", "mattermostUsername:" + input.Username}} {
			conflict, err := p.keycloakUserConflict(token, field.name, field.value)
			if err != nil {
				return nil, dashboard.Error(http.StatusBadGateway, "Could not check Keycloak for an existing account.")
			}
			if conflict {
				return nil, dashboard.Error(http.StatusConflict, "A Keycloak account already uses this email or Mattermost username.")
			}
		}
		preview.Summary = "Create one non-international Keycloak account."
		preview.Warnings = []string{"Email is marked verified. The password is temporary and must be changed at first login.", "International students must create their own accounts. Mattermost account creation happens when the user signs in; migration is not implemented."}
		preview.Changes = append(preview.Changes, dashboard.Change{Kind: "create_account", Username: input.Username, Before: "No account", After: input.FirstName + " " + input.LastName + " · " + input.Email})
		return preview, nil
	}
	if input.Action != internationalOnboardingAction {
		return nil, dashboard.Error(http.StatusBadRequest, "Choose an implemented dashboard action.")
	}
	return p.buildInternationalOnboardingPreview(userID, input)
}

func (p *Plugin) applyAdminPreview(ctx context.Context, userID string, input dashboard.Input, password string, preview *dashboard.Preview) map[string]any {
	if len(preview.Changes) == 0 {
		return map[string]any{"completed": 0, "failed": 0, "queued": 0, "message": "Nothing to change."}
	}
	if isKeycloakAccountAction(input.Action) {
		return p.applyKeycloakAccountAction(ctx, userID, input, preview)
	}
	if input.Action == "keycloak_new_user" {
		if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) {
			return map[string]any{"completed": 0, "failed": 1, "queued": 0, "message": "Account creation stopped because the dashboard or feature was disabled."}
		}
		if err := p.createKeycloakUser(input.Email, password, input.FirstName, input.LastName, input.Username, false); err != nil {
			p.reportError("Dashboard Keycloak account creation failed", "error", err)
			return map[string]any{"completed": 0, "failed": 1, "queued": 0, "message": "Account creation failed or its outcome is unknown. Generate a new preview to check for an existing account before retrying."}
		}
		return map[string]any{"completed": 1, "failed": 0, "queued": 0, "message": "Keycloak account created. The temporary password must be changed at first login."}
	}
	return p.applyInternationalOnboardingPreview(ctx, userID, preview)
}
