package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type interfaceFixTestAPI struct {
	plugin.API
	config configuration
	events []string
}

func (a *interfaceFixTestAPI) LoadPluginConfiguration(target any) error {
	*target.(*configuration) = a.config
	return nil
}

func (a *interfaceFixTestAPI) PublishWebSocketEvent(event string, _ map[string]any, _ *model.WebsocketBroadcast) {
	a.events = append(a.events, event)
}

func TestInterfaceFixConfigurationChange(t *testing.T) {
	api := &interfaceFixTestAPI{}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	if p.getConfiguration().ProfilePopoverWrapEnabled || p.getConfiguration().AdminConsoleLayoutFixEnabled || len(api.events) != 0 {
		t.Fatal("interface fixes should default to off without publishing an update")
	}
	api.config.ProfilePopoverWrapEnabled = true
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	if !p.getConfiguration().ProfilePopoverWrapEnabled || len(api.events) != 1 || api.events[0] != "interface_fixes_changed" {
		t.Fatalf("config=%+v events=%v", p.getConfiguration(), api.events)
	}
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	if len(api.events) != 1 {
		t.Fatalf("unchanged settings published events: %v", api.events)
	}
}

func TestInterfaceFixSettings(t *testing.T) {
	p := &Plugin{configuration: &configuration{ProfilePopoverWrapEnabled: true}}
	for _, tc := range []struct {
		name   string
		path   string
		method string
		user   string
		status int
	}{
		{"authenticated", "/interface-fixes", http.MethodGet, "user", http.StatusOK},
		{"anonymous", "/interface-fixes", http.MethodGet, "", http.StatusUnauthorized},
		{"wrong method", "/interface-fixes", http.MethodPost, "user", http.StatusMethodNotAllowed},
		{"unknown path", "/other", http.MethodGet, "user", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(tc.method, tc.path, nil)
			request.Header.Set("Mattermost-User-Id", tc.user)
			response := httptest.NewRecorder()
			p.ServeHTTP(nil, response, request)
			if response.Code != tc.status || response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d headers=%v", response.Code, response.Header())
			}
			if tc.status == http.StatusOK {
				var got map[string]bool
				if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if len(got) != 2 || !got["profile_popover_wrap"] || got["admin_console_layout"] {
					t.Fatalf("settings=%v", got)
				}
			}
		})
	}
}
