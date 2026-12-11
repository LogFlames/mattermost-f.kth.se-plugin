package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/notifications/server/notificationfree"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type notificationFreeHTTPTestAPI struct{ plugin.API }

func (*notificationFreeHTTPTestAPI) HasPermissionTo(userID string, permission *model.Permission) bool {
	return userID == "admin" && permission == model.PermissionManageSystem
}
func (*notificationFreeHTTPTestAPI) GetTeamsForUser(string) ([]*model.Team, *model.AppError) {
	return nil, nil
}

func TestNotificationFreeHTTPRoute(t *testing.T) {
	api := &notificationFreeHTTPTestAPI{}
	p := &Plugin{notificationFree: notificationfree.New(api, notificationfree.Config{Enabled: true}, "bot", "reporter")}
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
