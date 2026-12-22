package main

import (
	"bytes"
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
