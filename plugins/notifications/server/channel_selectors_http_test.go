package main

import (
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
