package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
)

type dashboardIdentityAPI struct {
	*adminTestAPI
	kv                map[string][]byte
	settings          map[string]any
	channel           *model.Channel
	teamID            string
	channelPermission bool
	placements        int
}

func (a *dashboardIdentityAPI) KVSet(key string, value []byte) *model.AppError {
	a.kv[key] = bytes.Clone(value)
	return nil
}
func (a *dashboardIdentityAPI) KVSetWithExpiry(key string, value []byte, _ int64) *model.AppError {
	a.kv[key] = bytes.Clone(value)
	return nil
}
func (a *dashboardIdentityAPI) KVGet(key string) ([]byte, *model.AppError) {
	return bytes.Clone(a.kv[key]), nil
}
func (a *dashboardIdentityAPI) KVSetWithOptions(key string, value []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
	if options.Atomic && !bytes.Equal(a.kv[key], options.OldValue) {
		return false, nil
	}
	if value == nil {
		delete(a.kv, key)
	} else {
		a.kv[key] = bytes.Clone(value)
	}
	return true, nil
}
func (a *dashboardIdentityAPI) LogInfo(string, ...any)          {}
func (a *dashboardIdentityAPI) GetPluginConfig() map[string]any { return a.settings }
func (a *dashboardIdentityAPI) GetTeam(teamID string) (*model.Team, *model.AppError) {
	return &model.Team{Id: teamID, DisplayName: "Team"}, nil
}
func (a *dashboardIdentityAPI) HasPermissionToTeam(userID, teamID string, permission *model.Permission) bool {
	return userID == "admin" && teamID == a.teamID && permission == model.PermissionManageTeam
}
func (a *dashboardIdentityAPI) HasPermissionToChannel(string, string, *model.Permission) bool {
	return a.channelPermission
}
func (a *dashboardIdentityAPI) GetChannel(id string) (*model.Channel, *model.AppError) {
	if a.channel != nil && a.channel.Id == id {
		return a.channel, nil
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *dashboardIdentityAPI) GetChannelMember(string, string) (*model.ChannelMember, *model.AppError) {
	return nil, testAppError(http.StatusNotFound)
}
func (a *dashboardIdentityAPI) AddChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
}
func (a *dashboardIdentityAPI) PluginHTTP(request *http.Request) *http.Response {
	if strings.HasSuffix(request.URL.Path, "/category-placement") {
		a.placements++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"version":1}`))}
	}
	return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}
}
func (a *dashboardIdentityAPI) GetTeamMember(teamID, userID string) (*model.TeamMember, *model.AppError) {
	return &model.TeamMember{TeamId: teamID, UserId: userID}, nil
}
func (a *dashboardIdentityAPI) GetUsersInTeam(_ string, page, perPage int) ([]*model.User, *model.AppError) {
	return a.users[min(page*perPage, len(a.users)):min((page+1)*perPage, len(a.users))], nil
}

func TestIdentityDashboardPreviewIsUserBoundAndNeverStoresPassword(t *testing.T) {
	p, base := newAdminTestPlugin(t)
	api := &dashboardIdentityAPI{adminTestAPI: base, kv: map[string][]byte{}}
	p.SetAPI(api)
	p.setConfiguration(&configuration{KeycloakEnabled: true, MigrationEnabled: true, KeycloakClientID: "test", KeycloakClientSecret: "test"})
	created := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/token"):
			_, _ = w.Write([]byte(`{"access_token":"test"}`))
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost:
			var account keycloakNewUserRequest
			if err := json.NewDecoder(r.Body).Decode(&account); err != nil || len(account.Credentials) != 1 || account.Credentials[0].Value != "temporary-test-password" {
				t.Error("incorrect temporary credential")
			}

			created++
			w.WriteHeader(http.StatusCreated)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
	}))
	t.Cleanup(server.Close)
	oldURL := keycloakURL
	keycloakURL = server.URL
	t.Cleanup(func() { keycloakURL = oldURL })
	call := func(user, endpoint string, body any) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/admin/"+endpoint, bytes.NewReader(data))
		r.Header.Set("Mattermost-User-Id", user)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		return w
	}
	w := call("admin", "preview", dashboard.Input{Action: "keycloak_new_user", Email: "test@example.org", Username: "test-user", FirstName: "Test", LastName: "User"})
	var preview dashboard.Preview
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil || len(preview.Changes) != 1 || created != 0 {
		t.Fatalf("preview failed: %d %s", w.Code, w.Body.String())
	}
	for _, value := range api.kv {
		if strings.Contains(string(value), "password") || strings.Contains(string(value), "test-secret") {
			t.Fatal("credentials stored with preview")
		}
	}
	if w = call("other-admin", "execute", map[string]string{"preview_id": preview.ID, "password": "temporary-test-password"}); w.Code != http.StatusConflict {
		t.Fatalf("another user could use preview: %d", w.Code)
	}
	if w = call("admin", "execute", map[string]string{"preview_id": preview.ID}); w.Code != http.StatusBadRequest || created != 0 {
		t.Fatalf("missing password not rejected: %d", w.Code)
	}
	if w = call("admin", "execute", map[string]string{"preview_id": preview.ID, "password": "temporary-test-password"}); w.Code != http.StatusOK || created != 1 || strings.Contains(w.Body.String(), "temporary-test-password") {
		t.Fatalf("execution failed: %d %s", w.Code, w.Body.String())
	}
	if w = call("admin", "execute", map[string]string{"preview_id": preview.ID, "password": "temporary-test-password"}); w.Code != http.StatusConflict || created != 1 {
		t.Fatalf("preview replay was accepted: %d", w.Code)
	}
}

func TestIdentityDashboardKeycloakInspection(t *testing.T) {
	p, base := newAdminTestPlugin(t)
	base.users[1].AuthData = model.NewPointer("linked-id")
	api := &dashboardIdentityAPI{adminTestAPI: base, kv: map[string][]byte{}}
	p.SetAPI(api)
	p.setConfiguration(&configuration{KeycloakEnabled: true, KeycloakClientID: "test", KeycloakClientSecret: "test"})
	mismatch := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/token"):
			_, _ = w.Write([]byte(`{"access_token":"test"}`))
		case strings.HasSuffix(r.URL.Path, "/users"):
			_, _ = w.Write([]byte(`[{"id":"keycloak-id"}]`))
		case strings.HasSuffix(r.URL.Path, "/users/keycloak-id"):
			authData := "linked-id"
			if mismatch {
				authData = "other-id"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "keycloak-id", "username": "linked-user", "email": "linked@example.org",
				"firstName": "Linked", "lastName": "User",
				"attributes": map[string][]string{"mattermostID": {authData}, "secret": {"private-value"}},
			})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
	}))
	t.Cleanup(server.Close)
	oldURL := keycloakURL
	keycloakURL = server.URL
	t.Cleanup(func() { keycloakURL = oldURL })
	call := func(actor string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/admin/keycloak-account", strings.NewReader(`{"username":"existing"}`))
		r.Header.Set("Mattermost-User-Id", actor)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		return w
	}
	if w := call("other"); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin inspection: %d", w.Code)
	}
	if w := call("admin"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "linked@example.org") ||
		strings.Contains(w.Body.String(), "linked-id") || strings.Contains(w.Body.String(), "private-value") ||
		strings.Contains(w.Body.String(), "attributes") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("inspection failed: %d %s", w.Code, w.Body.String())
	}
	if len(api.kv) != 0 {
		t.Fatal("account details were stored")
	}
	mismatch = true
	if w := call("admin"); w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), "other-id") {
		t.Fatalf("unverified account exposed: %d %s", w.Code, w.Body.String())
	}
}

type keycloakDashboardActionAPI struct {
	*dashboardIdentityAPI
	ban         *keycloakBanTestAPI
	createdUser *model.User
}

func (a *keycloakDashboardActionAPI) CreateUser(user *model.User) (*model.User, *model.AppError) {
	a.createdUser = user
	return user, nil
}

func (a *keycloakDashboardActionAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	return a.ban.CreatePost(post)
}
func (a *keycloakDashboardActionAPI) UpdateUserActive(userID string, active bool) *model.AppError {
	return a.ban.UpdateUserActive(userID, active)
}
func (a *keycloakDashboardActionAPI) GetDirectChannel(_, _ string) (*model.Channel, *model.AppError) {
	return &model.Channel{Id: "dm"}, nil
}
func (a *keycloakDashboardActionAPI) GetUsers(*model.UserGetOptions) ([]*model.User, *model.AppError) {
	return nil, nil
}
func (a *keycloakDashboardActionAPI) LogWarn(string, ...any)  {}
func (a *keycloakDashboardActionAPI) LogDebug(string, ...any) {}

func newKeycloakDashboardActionPlugin(t *testing.T) (*Plugin, *keycloakDashboardActionAPI, func(string, string, any) *httptest.ResponseRecorder) {
	t.Helper()
	p, base := newAdminTestPlugin(t)
	api := &keycloakDashboardActionAPI{
		dashboardIdentityAPI: &dashboardIdentityAPI{adminTestAPI: base, kv: map[string][]byte{}},
		ban:                  &keycloakBanTestAPI{adminTestAPI: base},
	}
	p.SetAPI(api)
	base.users[1].AuthService, base.users[1].AuthData = model.UserAuthServiceSaml, model.NewPointer("keycloak123")
	call := func(user, endpoint string, body any) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/admin/"+endpoint, bytes.NewReader(data))
		r.Header.Set("Mattermost-User-Id", user)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		return w
	}
	return p, api, call
}

func previewAndExecute(t *testing.T, call func(string, string, any) *httptest.ResponseRecorder, input dashboard.Input) (dashboard.Preview, map[string]any) {
	t.Helper()
	w := call("admin", "preview", input)
	var preview dashboard.Preview
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil {
		t.Fatalf("%s preview failed: %d %s", input.Action, w.Code, w.Body.String())
	}
	w = call("admin", "execute", map[string]string{"preview_id": preview.ID})
	var result map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatalf("%s execute failed: %d %s", input.Action, w.Code, w.Body.String())
	}
	return preview, result
}

func TestKeycloakDashboardAccountActions(t *testing.T) {
	p, api, call := newKeycloakDashboardActionPlugin(t)
	p.setConfiguration(&configuration{KeycloakEnabled: true, KeycloakClientID: "test", KeycloakClientSecret: "test", AuditChannelID: "audit", AuditLevel: "all", KeycloakModerationLogChannelID: "moderation"})
	var resetPassword string
	var banned map[string][]string
	deleted := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/token"):
			_, _ = w.Write([]byte(`{"access_token":"test"}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/users"):
			_, _ = w.Write([]byte(`[{"id":"kc-uuid","username":"existing-kc","email":"existing@example.org","attributes":{"mattermostID":["keycloak123"],"mattermostEmail":["existing@fysiksektionen.se"]}}]`))
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/users/kc-uuid/reset-password"):
			var credential keycloakCredential
			_ = json.NewDecoder(r.Body).Decode(&credential)
			resetPassword = credential.Value
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/users/kc-uuid"):
			var user keycloakUserRepresentation
			_ = json.NewDecoder(r.Body).Decode(&user)
			banned = user.Attributes
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/users/kc-uuid"):
			deleted++
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
	}))
	t.Cleanup(server.Close)
	oldURL := keycloakURL
	keycloakURL = server.URL
	t.Cleanup(func() { keycloakURL = oldURL })

	if w := call("other", "preview", dashboard.Input{Action: keycloakResetPasswordAction, Username: "existing"}); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin preview: %d", w.Code)
	}
	for _, input := range []dashboard.Input{
		{Action: keycloakBanAction, Username: "existing"},
		{Action: keycloakBanAction, Username: "existing", Params: map[string]string{"reason": strings.Repeat("x", maxKeycloakBanReasonLength+1)}},
		{Action: keycloakUnbanAction, Username: "existing", Params: map[string]string{"reason": "no"}},
		{Action: keycloakLoginMethodAction, Username: "existing", Params: map[string]string{"method": "password"}},
		{Action: keycloakDeleteAction, Username: "existing", Params: map[string]string{"mode": "other"}},
		{Action: keycloakDeleteAction, Email: "a@b.se", Params: map[string]string{"mode": "email", "deactivate": "yes"}},
		{Action: keycloakResetPasswordAction, Username: "missing"},
	} {
		if w := call("admin", "preview", input); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid %s %v accepted: %d %s", input.Action, input.Params, w.Code, w.Body.String())
		}
	}

	_, result := previewAndExecute(t, call, dashboard.Input{Action: keycloakResetPasswordAction, Username: "@existing"})
	secrets, _ := result[dashboard.SecretsResultKey].([]any)
	if resetPassword == "" || len(secrets) != 1 || secrets[0].(map[string]any)["value"] != resetPassword ||
		secrets[0].(map[string]any)["label"] != "Temporary password for @existing" || result["completed"] != float64(1) {
		t.Fatalf("reset result did not return the password as a secret: %v", result)
	}
	if strings.Contains(result["message"].(string), resetPassword) {
		t.Fatal("password leaked into the message")
	}
	for _, post := range api.ban.posts {
		if strings.Contains(post.Message, resetPassword) {
			t.Fatal("password leaked into a post")
		}
	}
	for _, value := range api.kv {
		if strings.Contains(string(value), resetPassword) {
			t.Fatal("password stored in KV")
		}
	}

	preview, result := previewAndExecute(t, call, dashboard.Input{Action: keycloakBanAction, Username: "existing", Params: map[string]string{"reason": "  repeated \n abuse "}})
	if len(preview.Changes) != 2 || preview.Changes[0].After != "Banned: repeated abuse" || preview.Changes[1].After != "Deactivated" || result["completed"] != float64(1) {
		t.Fatalf("ban preview or result: %+v %v", preview, result)
	}
	if keycloakMigrationAttribute(&keycloakUserRepresentation{Attributes: banned}, "banReason") != "repeated abuse" || len(api.ban.activeUpdates) != 1 || api.ban.activeUpdates[0].active {
		t.Fatalf("ban side effects: %v %+v", banned, api.ban.activeUpdates)
	}
	moderation := false
	for _, post := range api.ban.posts {
		moderation = moderation || (post.ChannelId == "moderation" && strings.Contains(post.Message, "repeated abuse"))
	}
	if !moderation {
		t.Fatal("moderation log was not posted")
	}

	preview, result = previewAndExecute(t, call, dashboard.Input{Action: keycloakDeleteAction, Email: "existing@fysiksektionen.se", Params: map[string]string{"mode": "email"}})
	if len(preview.Changes) != 1 || !strings.Contains(preview.Changes[0].Channel, "kc-uuid") || !strings.Contains(preview.Changes[0].Before, "existing-kc") ||
		!strings.Contains(preview.Changes[0].Before, "existing@example.org") || deleted != 1 || result["completed"] != float64(1) {
		t.Fatalf("delete preview or result: %+v %v", preview, result)
	}
}

func TestKeycloakDashboardMigrateGoogleCreateReturnsSecret(t *testing.T) {
	p, api, call := newKeycloakDashboardActionPlugin(t)
	created := ""
	key := setupGoogleTestTransport(t, func(r *http.Request) (int, string) {
		switch {
		case r.URL.Host == "oauth2.googleapis.com", r.URL.Path == "/realms/mattermost/protocol/openid-connect/token":
			return 200, `{"access_token":"token"}`
		case r.URL.Path == "/admin/directory/v1/customer/my_customer/orgunits":
			return 200, `{"organizationUnits":[{"orgUnitPath":"/Teknologer/Teknologer i F-24"},{"orgUnitPath":"/Icke-teknologer"}]}`
		case r.URL.Host == "admin.googleapis.com" && r.Method == http.MethodGet:
			return 404, `{}`
		case r.URL.Host == "admin.googleapis.com" && r.Method == http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			created, _ = body["password"].(string)
			return 200, `{"id":"google123","primaryEmail":"existing@fysiksektionen.se"}`
		case r.URL.Path == "/admin/realms/mattermost/users" && r.Method == http.MethodGet:
			if r.URL.Query().Get("q") == "mattermostID:keycloak123" {
				return 200, `[{"id":"keycloak-uuid","username":"old","email":"existing@kth.se","attributes":{"mattermostID":["keycloak123"]}}]`
			}
			return 200, `[]`
		case r.URL.Path == "/admin/realms/mattermost/users/keycloak-uuid" && r.Method == http.MethodPut:
			return 204, ""
		}
		t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		return 404, `{}`
	})
	p.setConfiguration(&configuration{MigrationEnabled: true, KeycloakClientID: "test", KeycloakClientSecret: "test", KeycloakMigrationGoogleServiceAccountKey: key, KeycloakMigrationGoogleAdminEmail: "admin@fysiksektionen.se"})
	oldURL := keycloakURL
	keycloakURL = "https://keycloak.test"
	t.Cleanup(func() { keycloakURL = oldURL })

	for _, params := range []map[string]string{
		{"mode": "create-kth", "kth_id": "existing"},
		{"mode": "create-kth", "kth_id": "existing@kth.se", "org_unit": "f24"},
		{"mode": "create-kth", "kth_id": "existing", "org_unit": "f24", "google_email": "x@fysiksektionen.se"},
		{"mode": "bind", "google_email": "existing@fysiksektionen.se", "org_unit": "f24"},
		{"mode": "unmigrate", "login": "google"},
		{"mode": "create-kth", "kth_id": "existing", "org_unit": "f24", "login": "password"},
		{"mode": "rename"},
	} {
		if w := call("admin", "preview", dashboard.Input{Action: keycloakMigrateGoogleAction, Username: "existing", Params: params}); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid params %v accepted: %d %s", params, w.Code, w.Body.String())
		}
	}
	if w := call("admin", "preview", dashboard.Input{Action: keycloakMigrateGoogleAction, Username: "existing", Params: map[string]string{"mode": "create-kth", "kth_id": "existing", "org_unit": "f99"}}); w.Code != http.StatusConflict {
		t.Fatalf("unknown org unit: %d %s", w.Code, w.Body.String())
	}
	preview, result := previewAndExecute(t, call, dashboard.Input{Action: keycloakMigrateGoogleAction, Username: "existing", Params: map[string]string{"mode": "create-kth", "kth_id": "existing", "org_unit": "f24"}})
	if api.users[1].AuthService != model.ServiceOpenid {
		t.Fatalf("migration did not switch login: %+v", api.users[1])
	}
	secrets, _ := result[dashboard.SecretsResultKey].([]any)
	if created == "" || len(secrets) != 1 || secrets[0].(map[string]any)["value"] != created || result["completed"] != float64(1) || strings.Contains(result["message"].(string), created) {
		t.Fatalf("migration result: %v", result)
	}
	if !strings.Contains(w2s(preview), "/Teknologer/Teknologer i F-24") || !strings.Contains(w2s(preview), "existing@fysiksektionen.se") {
		t.Fatalf("preview misses the org unit or Google account: %+v", preview)
	}
}

func TestKeycloakDashboardMigrateToKeycloak(t *testing.T) {
	for _, mode := range []string{"prep", "create", "bind", "update"} {
		t.Run(mode, func(t *testing.T) {
			p, api, call := newKeycloakDashboardActionPlugin(t)
			user := api.users[1]
			user.AuthService, user.AuthData = model.ServiceOpenid, model.NewPointer("google123")
			input := dashboard.Input{Action: keycloakMigrateKeycloakAction, Username: user.Username, Params: map[string]string{"mode": mode}}
			if mode == "prep" {
				user.AuthData = model.NewPointer("unrelated-google-id")
				input.Username = ""
				input.Params["google_email"] = "student@fysiksektionen.se"
			} else if mode != "update" {
				input.Params["keycloak_email"] = "student@example.org"
			}
			var credential string
			var profile keycloakUserRepresentation
			key := setupGoogleTestTransport(t, func(r *http.Request) (int, string) {
				switch {
				case r.URL.Host == "oauth2.googleapis.com", r.URL.Path == "/realms/mattermost/protocol/openid-connect/token":
					return 200, `{"access_token":"token"}`
				case r.URL.Host == "admin.googleapis.com" && r.Method == http.MethodGet:
					return 200, `{"id":"google123","primaryEmail":"student@fysiksektionen.se","name":{"givenName":"Google","familyName":"Student"}}`
				case mode != "prep" && r.URL.Path == "/admin/realms/mattermost/users" && r.Method == http.MethodGet:
					switch {
					case mode == "update" && r.URL.Query().Get("q") == "mattermostID:google123":
						return 200, `[{"id":"kc-id","username":"old","attributes":{"mattermostID":["google123"],"accountMigrated":["True"]}}]`
					case r.URL.Query().Get("email") == "student@example.org" && mode == "bind":
						return 200, `[{"id":"kc-id","username":"old","firstName":"Keycloak","email":"student@example.org","attributes":{"mattermostID":["keycloak123"]}}]`
					case r.URL.Query().Get("email") == "student@example.org" && credential != "":
						return 200, `[{"id":"kc-id","username":"student@example.org","email":"student@example.org"}]`
					default:
						return 200, `[]`
					}
				case mode == "create" && r.URL.Path == "/admin/realms/mattermost/users" && r.Method == http.MethodPost:
					var body keycloakNewUserRequest
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Credentials) != 1 || !body.Credentials[0].Temporary {
						t.Fatal("expected a temporary Keycloak credential")
					}
					credential = body.Credentials[0].Value
					return 201, ""
				case mode != "prep" && r.URL.Path == "/admin/realms/mattermost/users/kc-id" && r.Method == http.MethodPut:
					if err := json.NewDecoder(r.Body).Decode(&profile); err != nil {
						t.Fatal(err)
					}
					return 204, ""
				}
				t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				return 404, `{}`
			})
			oldURL := keycloakURL
			keycloakURL = "https://keycloak.test"
			t.Cleanup(func() { keycloakURL = oldURL })
			config := &configuration{
				KeycloakClientID: "test", KeycloakClientSecret: "test",
				KeycloakMigrationGoogleServiceAccountKey: key, KeycloakMigrationGoogleAdminEmail: "admin@fysiksektionen.se",
			}
			p.setConfiguration(config)
			if w := call("admin", "preview", input); w.Code != http.StatusServiceUnavailable {
				t.Fatalf("disabled migration preview: %d", w.Code)
			}
			enabled := *config
			enabled.MigrationEnabled = true
			p.setConfiguration(&enabled)
			if w := call("other", "preview", input); w.Code != http.StatusForbidden {
				t.Fatalf("non-admin migration preview: %d", w.Code)
			}
			w := call("admin", "preview", input)
			var preview dashboard.Preview
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil ||
				credential != "" || profile.ID != "" || api.createdUser != nil || user.AuthService != model.ServiceOpenid {
				t.Fatalf("preview failed or wrote to an account: %d %s", w.Code, w.Body.String())
			}
			w = call("admin", "execute", map[string]string{"preview_id": preview.ID})
			var result map[string]any
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result["completed"] != float64(1) {
				t.Fatalf("execution failed: %d %s", w.Code, w.Body.String())
			}
			if mode == "prep" {
				if created := api.createdUser; created == nil || created.Username != "student" || created.AuthService != model.ServiceOpenid || *created.AuthData != "google123" ||
					!strings.Contains(w2s(preview), "student@fysiksektionen.se") {
					t.Fatalf("incorrect prepared account or preview: %+v", preview)
				}
			} else if user.AuthService != model.UserAuthServiceSaml || *user.AuthData != "google123" || profile.Username != "student" ||
				keycloakMigrationAttribute(&profile, "allowMattermostLogin") != "True" || !strings.Contains(w2s(preview), "Keycloak/SAML") {
				t.Fatalf("incorrect migration or preview: %+v", preview)
			}
			if mode == "bind" && (profile.FirstName != "Keycloak" || profile.Email != "student@example.org" || keycloakMigrationAttribute(&profile, "migratedFromID") != "keycloak123") {
				t.Fatal("bind did not preserve the Keycloak profile and original identity")
			}
			if mode == "create" {
				secrets, _ := result[dashboard.SecretsResultKey].([]any)
				delete(result, dashboard.SecretsResultKey)
				if credential == "" || len(secrets) != 1 || secrets[0].(map[string]any)["value"] != credential || strings.Contains(w2s(result), credential) {
					t.Fatal("temporary password was missing or exposed outside secrets")
				}
			} else if _, ok := result[dashboard.SecretsResultKey]; ok {
				t.Fatal("non-create migration returned a secret")
			}
		})
	}
}

func w2s(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func TestKeycloakDashboardOrgUnitsAndStatus(t *testing.T) {
	p, _, _ := newKeycloakDashboardActionPlugin(t)
	key := setupGoogleTestTransport(t, func(r *http.Request) (int, string) {
		if r.URL.Host == "oauth2.googleapis.com" {
			return 200, `{"access_token":"token"}`
		}
		return 200, `{"organizationUnits":[{"orgUnitPath":"/Teknologer/Teknologer i F-24"},{"orgUnitPath":"/Icke-teknologer"}]}`
	})
	get := func(user, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Mattermost-User-Id", user)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		return w
	}
	p.setConfiguration(&configuration{MigrationEnabled: true})
	if w := get("admin", "/admin/keycloak-org-units"); w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "org_units") {
		t.Fatalf("unconfigured Google: %d %s", w.Code, w.Body.String())
	}
	p.setConfiguration(&configuration{MigrationEnabled: true, KeycloakMigrationGoogleServiceAccountKey: key, KeycloakMigrationGoogleAdminEmail: "admin@fysiksektionen.se"})
	if w := get("other", "/admin/keycloak-org-units"); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin org units: %d", w.Code)
	}
	w := get("admin", "/admin/keycloak-org-units")
	var body struct {
		OrgUnits []googleOrgUnitOption `json:"org_units"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.OrgUnits) != 2 ||
		body.OrgUnits[0] != (googleOrgUnitOption{Key: "external", Unit: "/Icke-teknologer", Category: "external"}) ||
		body.OrgUnits[1] != (googleOrgUnitOption{Key: "f-24", Unit: "/Teknologer/Teknologer i F-24", Category: "kth"}) {
		t.Fatalf("org units: %d %s", w.Code, w.Body.String())
	}

	p.setConfiguration(&configuration{KeycloakEnabled: true, KeycloakClientSecret: "super-secret", KeycloakClientID: "client"})
	if err := p.configState.Record(nil); err != nil {
		t.Fatal(err)
	}
	items := p.dashboardStatus(context.Background())
	if items[0].Label != "Configuration" || strings.Contains(w2s(items), "super-secret") || !strings.Contains(w2s(items), `"Keycloak client credentials","value":"Configured"`) {
		t.Fatalf("status: %s", w2s(items))
	}
}
