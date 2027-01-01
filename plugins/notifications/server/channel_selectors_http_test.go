package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/channelselector"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type channelSelectorsHTTPTestAPI struct{ plugin.API }

func (*channelSelectorsHTTPTestAPI) HasPermissionTo(userID string, permission *model.Permission) bool {
	return userID == "admin" && permission == model.PermissionManageSystem
}
func (*channelSelectorsHTTPTestAPI) GetTeamsForUser(string) ([]*model.Team, *model.AppError) {
	return nil, nil
}

func TestNotificationFreeHTTPRoute(t *testing.T) {
	api := &channelSelectorsHTTPTestAPI{}
	p := &Plugin{}
	p.notificationFree = channelselector.New(api, channelselector.Config{Enabled: true}, "bot", "reporter", p.notificationFreeDefinition())
	request := httptest.NewRequest(http.MethodGet, "/notification-free-channels", nil)
	request.Header.Set("Mattermost-User-Id", "admin")
	response := httptest.NewRecorder()
	p.ServeHTTP(nil, response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"channels":[]`) {
		t.Fatalf("unexpected response: %d %s", response.Code, response.Body)
	}

	p.notificationFree = nil
	response = httptest.NewRecorder()
	p.ServeHTTP(nil, response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable feature returned %d", response.Code)
	}
	response = httptest.NewRecorder()
	p.ServeHTTP(nil, response, httptest.NewRequest(http.MethodGet, "/unknown", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("unknown route returned %d", response.Code)
	}
}

func TestMutedChannelsHTTPAuthorization(t *testing.T) {
	api := &channelSelectorsHTTPTestAPI{}
	p := &Plugin{}
	p.mutedChannel = channelselector.New(api, channelselector.Config{Enabled: true}, "muted-bot", "reporter", p.mutedChannelDefinition())
	for _, tc := range []struct {
		user string
		want int
	}{
		{"", http.StatusUnauthorized},
		{"user", http.StatusForbidden},
		{"admin", http.StatusOK},
	} {
		request := httptest.NewRequest(http.MethodGet, "/muted-channels", nil)
		request.Header.Set("Mattermost-User-Id", tc.user)
		response := httptest.NewRecorder()
		p.ServeHTTP(nil, response, request)
		if response.Code != tc.want {
			t.Errorf("user %q: got %d, want %d", tc.user, response.Code, tc.want)
		}
	}
}

type channelSelectorsStatusTestAPI struct {
	channelSelectorsHTTPTestAPI
	kv map[string][]byte
}

func (a *channelSelectorsStatusTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	return a.kv[key], nil
}

func TestDashboardStatusIsAdminOnlyAndCountsPendingMemberUpdates(t *testing.T) {
	api := &channelSelectorsStatusTestAPI{kv: map[string][]byte{
		"muted_channel_channels":     []byte(`{"c1":true,"c2":true}`),
		"muted_channel_channel_c1":   []byte(`{"admin":true,"members":{"u1":true,"u2":true},"pending":{"u1":true,"u2":true}}`),
		"muted_channel_channel_c2":   []byte(`{"admin":false,"members":{},"pending":{}}`),
		"notification_free_channels": []byte(`{}`),
	}}
	p := &Plugin{config: configuration{MutedChannelEnabled: true}}
	p.SetAPI(api)
	p.mutedChannel = channelselector.New(api, channelselector.Config{Enabled: true}, "muted-bot", "reporter", p.mutedChannelDefinition())
	p.notificationFree = channelselector.New(api, channelselector.Config{}, "bot", "reporter", p.notificationFreeDefinition())
	request := func(user string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/admin/status", nil)
		req.Header.Set("Mattermost-User-Id", user)
		response := httptest.NewRecorder()
		p.ServeHTTP(nil, response, req)
		return response
	}
	if code := request("user").Code; code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d", code)
	}
	var body struct {
		Items []struct{ Label, Value, Level string } `json:"items"`
	}
	if err := json.NewDecoder(request("admin").Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, item := range body.Items {
		values[item.Label] = item.Value + "/" + item.Level
	}
	if values["Muted channels selected"] != "1/info" || values["Muted queued updates"] != "2 member update(s)/warning" {
		t.Fatalf("status = %+v", body.Items)
	}
}
