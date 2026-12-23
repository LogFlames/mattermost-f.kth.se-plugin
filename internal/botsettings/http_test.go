package botsettings

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

type botAPI struct {
	user *model.User
	bot  *model.Bot
	err  *model.AppError
}

func (a botAPI) GetUser(string) (*model.User, *model.AppError)     { return a.user, a.err }
func (a botAPI) GetBot(string, bool) (*model.Bot, *model.AppError) { return a.bot, a.err }

func TestHandlerAuthorizationAndFailures(t *testing.T) {
	id, other := model.NewId(), model.NewId()
	active := botAPI{user: &model.User{Id: id, IsBot: true}, bot: &model.Bot{UserId: id}}
	for _, tc := range []struct {
		name, method, path, caller, botID string
		api                               botAPI
		providerErr                       error
		unavailable                       error
		want                              int
		calls                             int
	}{
		{name: "bot", method: "GET", path: "/settings", caller: id, botID: id, api: active, want: 200, calls: 1},
		{name: "anonymous", method: "GET", path: "/settings", botID: id, api: active, want: 401},
		{name: "other user", method: "GET", path: "/settings", caller: other, botID: id, api: active, want: 403},
		{name: "other consumer", method: "GET", path: "/other", caller: id, botID: other, api: active, want: 403},
		{name: "wrong method", method: "POST", path: "/settings", caller: id, botID: id, api: active, want: 405},
		{name: "unknown", method: "GET", path: "/unknown", caller: id, botID: id, api: active, want: 404},
		{name: "unset", method: "GET", path: "/settings", caller: id, api: active, want: 503},
		{name: "human account", method: "GET", path: "/settings", caller: id, botID: id, api: botAPI{user: &model.User{Id: id}}, want: 503},
		{name: "deleted user", method: "GET", path: "/settings", caller: id, botID: id, api: botAPI{user: &model.User{Id: id, IsBot: true, DeleteAt: 1}}, want: 503},
		{name: "deleted bot", method: "GET", path: "/settings", caller: id, botID: id, api: botAPI{user: active.user, bot: &model.Bot{UserId: id, DeleteAt: 1}}, want: 503},
		{name: "missing bot", method: "GET", path: "/settings", caller: id, botID: id, api: botAPI{user: active.user}, want: 503},
		{name: "API error", method: "GET", path: "/settings", caller: id, botID: id, api: botAPI{err: &model.AppError{StatusCode: 500}}, want: 503},
		{name: "resolution failure", method: "GET", path: "/settings", caller: id, botID: id, api: active, providerErr: errors.New("private details"), want: 500, calls: 1},
		{name: "invalid configuration", method: "GET", path: "/settings", caller: id, botID: id, api: active, unavailable: errors.New("private details"), want: 503},
		{name: "anonymous invalid configuration", method: "GET", path: "/settings", botID: id, api: active, unavailable: errors.New("private details"), want: 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, reports := 0, 0
			provider := func() Endpoint {
				return Endpoint{BotID: tc.botID, Unavailable: tc.unavailable, Settings: func(context.Context) (any, error) {
					calls++
					return map[string]bool{"settings": true}, tc.providerErr
				}}
			}
			handler := Handler{API: tc.api, Routes: map[string]func() Endpoint{"/settings": provider, "/other": provider}, ReportError: func(error) { reports++ }}
			request := httptest.NewRequest(tc.method, tc.path+"?user_id="+id, nil)
			request.Header.Set("Mattermost-User-ID", tc.caller)
			writer := httptest.NewRecorder()
			handler.ServeHTTP(writer, request)
			if writer.Code != tc.want || calls != tc.calls {
				t.Fatalf("status %d, provider calls %d; want %d/%d: %s", writer.Code, calls, tc.want, tc.calls, writer.Body)
			}
			if writer.Header().Get("Cache-Control") != "no-store" || writer.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("unsafe response headers: %v", writer.Header())
			}
			if tc.want == 405 && writer.Header().Get("Allow") != "GET" {
				t.Fatal("missing Allow header")
			}
			if tc.want >= 500 && reports == 0 {
				t.Fatal("operational failure not reported")
			}
			if tc.want != 200 && (strings.Contains(writer.Body.String(), `"settings"`) || strings.Contains(writer.Body.String(), "private details")) {
				t.Fatalf("leaked partial settings or diagnostics: %s", writer.Body)
			}
		})
	}
}

func TestHandlerEncodingFailureIsNotSuccess(t *testing.T) {
	id := model.NewId()
	reports := 0
	handler := Handler{
		API: botAPI{user: &model.User{Id: id, IsBot: true}, bot: &model.Bot{UserId: id}},
		Routes: map[string]func() Endpoint{"/settings": func() Endpoint {
			return Endpoint{BotID: id, Settings: func(context.Context) (any, error) { return make(chan int), nil }}
		}},
		ReportError: func(error) { reports++ },
	}
	request := httptest.NewRequest("GET", "/settings", nil)
	request.Header.Set("Mattermost-User-ID", id)
	writer := httptest.NewRecorder()
	handler.ServeHTTP(writer, request)
	if writer.Code != 500 || reports != 1 {
		t.Fatalf("encoding failure status %d, reports %d", writer.Code, reports)
	}
}
