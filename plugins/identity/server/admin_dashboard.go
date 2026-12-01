package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

func adminError(status int, message string) *model.AppError {
	return model.NewAppError("adminDashboard", "plugin.admin_dashboard", nil, message, status)
}

func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path == "/admin/keycloak-account" {
		p.serveAdminKeycloakAccount(w, r)
		return
	}
	dashboard.Handler{
		API: p.API, Actions: []string{"internationals", "keycloak_new_user", "keycloak_inspect"},
		Options: p.adminOptions, Build: p.buildAdminPreview, Apply: p.applyAdminPreview,
		Report:   func(message string) { p.reportError("Dashboard operation failed", "detail", message) },
		Audit:    p.audit,
		Password: func(input dashboard.Input) bool { return input.Action == "keycloak_new_user" },
		Available: func(action string) bool {
			config := p.getConfiguration()
			return config.Enabled && ((action == "internationals" && config.InternationalStudents_OnOffBool) ||
				((action == "keycloak_new_user" || action == "keycloak_inspect") && config.KeycloakEnabled))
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
	if !dashboard.Enabled(p.API) || !config.Enabled || !config.KeycloakEnabled {
		fail(http.StatusServiceUnavailable, "The dashboard or Keycloak feature is disabled.")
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
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || strings.TrimSpace(input.Username) == "" {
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
		"username": user.Username, "auth_service": user.AuthService, "auth_data": user.AuthData, "keycloak": profile,
	})
}

func (p *Plugin) adminOptions(_ context.Context, userID, teamID string) (map[string]any, *model.AppError) {
	teams, err := p.API.GetTeams()
	if err != nil {
		return nil, adminError(http.StatusInternalServerError, "Could not load your teams.")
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
		return nil, adminError(http.StatusForbidden, "You do not have access to this team.")
	}
	return map[string]any{"system_admin": true, "teams": options, "channels": []any{}}, nil
}

func (p *Plugin) adminCanManageChannel(userID string, channel *model.Channel) bool {
	permission := model.PermissionManagePublicChannelMembers
	if channel.Type == model.ChannelTypePrivate {
		permission = model.PermissionManagePrivateChannelMembers
	}
	return p.API.HasPermissionToChannel(userID, channel.Id, permission)
}

func (p *Plugin) buildAdminPreview(ctx context.Context, userID string, input dashboard.Input) (*dashboard.Preview, *model.AppError) {
	preview := &dashboard.Preview{Changes: []dashboard.Change{}, Warnings: []string{}}
	if input.Action == "keycloak_new_user" {
		if !p.API.HasPermissionTo(userID, model.PermissionManageSystem) {
			return nil, adminError(http.StatusForbidden, "Only system admins can create Keycloak accounts.")
		}
		if validateKeycloakEmail(input.Email) != nil || !model.IsValidUsername(input.Username) || strings.TrimSpace(input.FirstName) == "" || strings.TrimSpace(input.LastName) == "" {
			return nil, adminError(http.StatusBadRequest, "Enter a valid email, Mattermost username, first name, and last name.")
		}
		if err := p.checkMattermostUserConflicts(input.Email, input.Username); err != nil {
			return nil, adminError(http.StatusConflict, err.Error())
		}
		config := p.getConfiguration()
		if config.KeycloakClientID == "" || config.KeycloakClientSecret == "" {
			return nil, adminError(http.StatusBadRequest, "Configure the Keycloak client credentials in the System Console first.")
		}
		token, err := p.getKeycloakAccessToken(config.KeycloakClientID, config.KeycloakClientSecret)
		if err != nil {
			return nil, adminError(http.StatusBadGateway, "Could not authenticate with Keycloak.")
		}
		for _, field := range []struct{ name, value string }{{"email", input.Email}, {"q", "mattermostUsername:" + input.Username}} {
			conflict, err := p.keycloakUserConflict(token, field.name, field.value)
			if err != nil {
				return nil, adminError(http.StatusBadGateway, "Could not check Keycloak for an existing account.")
			}
			if conflict {
				return nil, adminError(http.StatusConflict, "A Keycloak account already uses this email or Mattermost username.")
			}
		}
		preview.Summary = "Create one non-international Keycloak account."
		preview.Warnings = []string{"Email is marked verified. The password is temporary and must be changed at first login.", "International students must create their own accounts. Mattermost account creation happens when the user signs in; migration is not implemented."}
		preview.Changes = append(preview.Changes, dashboard.Change{Kind: "create_account", Username: input.Username, Before: "No account", After: input.FirstName + " " + input.LastName + " · " + input.Email})
		return preview, nil
	}
	if input.Action != "internationals" {
		return nil, adminError(http.StatusBadRequest, "Choose an implemented dashboard action.")
	}
	if input.TeamID == "" {
		return nil, adminError(http.StatusBadRequest, "Choose a team.")
	}
	if !p.API.HasPermissionToTeam(userID, input.TeamID, model.PermissionManageTeam) {
		return nil, adminError(http.StatusForbidden, "Only team admins can run this action.")
	}
	team, appErr := p.API.GetTeam(input.TeamID)
	if appErr != nil || team == nil || team.DeleteAt != 0 {
		return nil, adminError(http.StatusBadRequest, "Choose an active team.")
	}
	var config configuration
	data, err := json.Marshal(p.API.GetPluginConfig())
	if err != nil || json.Unmarshal(data, &config) != nil {
		return nil, adminError(http.StatusInternalServerError, "Could not load plugin settings.")
	}
	channelIDs := slices.Clone(config.InternationalStudents_DefaultChannels)
	slices.Sort(channelIDs)
	channels := []*model.Channel{}
	for _, id := range slices.Compact(channelIDs) {
		channel, err := p.API.GetChannel(id)
		if err != nil || channel == nil || channel.DeleteAt != 0 || (channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
			return nil, adminError(http.StatusBadRequest, "An international default channel is unavailable. Review the System Console settings.")
		}
		if !p.API.HasPermissionToTeam(userID, channel.TeamId, model.PermissionManageTeam) && !p.adminCanManageChannel(userID, channel) {
			return nil, adminError(http.StatusForbidden, "You need permission to manage members in every configured international channel, including channels on other teams.")
		}
		channels = append(channels, channel)
	}
	preview.Summary = "Re-add tracked international students from " + team.DisplayName + " to configured international channels."
	preview.Warnings = []string{"Targets can include configured channels on other teams. Existing memberships are unchanged. Category placement is queued through the teams and channels plugin."}
	for page := 0; ; page++ {
		if ctx.Err() != nil {
			return nil, adminError(http.StatusRequestTimeout, "Preview cancelled. Nothing was changed.")
		}
		users, err := p.API.GetUsersInTeam(input.TeamID, page, 100)
		if err != nil {
			return nil, adminError(http.StatusInternalServerError, "Could not list team members.")
		}
		for _, user := range users {
			if user == nil || user.DeleteAt != 0 || !slices.Contains(config.InternationalStudents_Users, user.Id) {
				continue
			}
			for _, channel := range channels {
				_, err := p.API.GetChannelMember(channel.Id, user.Id)
				if err != nil && err.StatusCode != http.StatusNotFound {
					return nil, adminError(http.StatusInternalServerError, "Could not check channel membership. Nothing was changed.")
				}
				if err != nil {
					preview.Changes = append(preview.Changes, dashboard.Change{Kind: "add_member", UserID: user.Id, Username: user.Username, ChannelID: channel.Id, Channel: channel.DisplayName, Before: "Not a member", After: "Channel member"})
				}
			}
		}
		if len(preview.Changes) > 10000 {
			return nil, adminError(http.StatusBadRequest, "This preview exceeds 10,000 changes. Narrow the scope before retrying.")
		}
		if len(users) < 100 {
			break
		}
	}
	sort.Slice(preview.Changes, func(i, j int) bool {
		a, b := preview.Changes[i], preview.Changes[j]
		return a.ChannelID+"\x00"+a.UserID+"\x00"+a.Kind < b.ChannelID+"\x00"+b.UserID+"\x00"+b.Kind
	})
	return preview, nil
}

func (p *Plugin) applyAdminPreview(ctx context.Context, userID string, input dashboard.Input, password string, preview *dashboard.Preview) map[string]any {
	if len(preview.Changes) == 0 {
		return map[string]any{"completed": 0, "failed": 0, "queued": 0, "message": "Nothing to change."}
	}
	if input.Action == "keycloak_new_user" {
		if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) {
			return map[string]any{"completed": 0, "failed": 1, "queued": 0, "message": "Account creation stopped because the dashboard or feature was disabled."}
		}
		if err := p.createKeycloakUser(input.Email, password, input.FirstName, input.LastName, input.Username, false); err != nil {
			p.reportError("Dashboard Keycloak account creation failed", "error", err.Error())
			return map[string]any{"completed": 0, "failed": 1, "queued": 0, "message": "Account creation failed or its outcome is unknown. Generate a new preview to check for an existing account before retrying."}
		}
		return map[string]any{"completed": 1, "failed": 0, "queued": 0, "message": "Keycloak account created. The temporary password must be changed at first login."}
	}
	queued, failed := 0, 0
	for _, change := range preview.Changes {
		config := p.getConfiguration()
		if ctx.Err() != nil || !dashboard.AvailableDuringApply(ctx) || !config.Enabled || !config.InternationalStudents_OnOffBool {
			failed = len(preview.Changes) - queued
			break
		}
		member, memberErr := p.API.GetTeamMember(input.TeamID, change.UserID)
		user, userErr := p.API.GetUser(change.UserID)
		if memberErr != nil || member == nil || member.DeleteAt != 0 || userErr != nil || user == nil || user.DeleteAt != 0 {
			failed++
			continue
		}
		if err := p.queueReviewedChannelRetry(change.UserID, input.TeamID, change.ChannelID); err != nil {
			p.reportError("Could not queue dashboard onboarding retry", "user_id", change.UserID, "error", err.Error())
			failed++
			continue
		}
		queued++
	}
	message := "Reviewed channel additions and category placement queued in the background."
	if failed > 0 {
		message += " Some changes failed. Review a fresh preview before retrying."
	}
	return map[string]any{"completed": 0, "failed": failed, "queued": queued, "message": message}
}
