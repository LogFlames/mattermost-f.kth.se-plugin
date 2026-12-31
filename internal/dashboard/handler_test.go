package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type dashboardTestAPI struct {
	plugin.API
	admin bool
	kv    map[string][]byte
}

func (a *dashboardTestAPI) HasPermissionTo(string, *model.Permission) bool { return a.admin }
func (a *dashboardTestAPI) KVSetWithExpiry(key string, data []byte, _ int64) *model.AppError {
	a.kv[key] = bytes.Clone(data)
	return nil
}
func (a *dashboardTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	return bytes.Clone(a.kv[key]), nil
}
func (a *dashboardTestAPI) KVSetWithOptions(key string, data []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
	if !bytes.Equal(a.kv[key], options.OldValue) {
		return false, nil
	}
	a.kv[key] = bytes.Clone(data)
	return true, nil
}
func (a *dashboardTestAPI) LogInfo(string, ...any) {}

func TestDashboardCapabilitiesAreJSON(t *testing.T) {
	h := Handler{API: &dashboardTestAPI{admin: true}, Actions: []string{"test"}}
	r := httptest.NewRequest(http.MethodGet, "/admin/capabilities", nil)
	r.Header.Set("Mattermost-User-Id", "admin")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q; Client4 only parses JSON responses", got)
	}
}

func TestDashboardRechecksAvailabilityAndPermission(t *testing.T) {
	for _, scenario := range []string{"feature", "permission"} {
		t.Run(scenario, func(t *testing.T) {
			api := &dashboardTestAPI{admin: true, kv: map[string][]byte{}}
			feature, builds, applied := true, 0, false
			h := Handler{
				API: api, Available: func(string) bool { return feature },
				Build: func(context.Context, string, Input) (*Preview, *model.AppError) {
					builds++
					if builds == 2 {
						switch scenario {
						case "feature":
							feature = false
						case "permission":
							api.admin = false
						}
					}
					return &Preview{Changes: []Change{{Kind: "change"}}}, nil
				},
				Apply: func(context.Context, string, Input, string, *Preview) map[string]any {
					applied = true
					return nil
				},
			}
			call := func(path string, value any) *httptest.ResponseRecorder {
				data, _ := json.Marshal(value)
				r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
				r.Header.Set("Mattermost-User-Id", "admin")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				return w
			}
			w := call("/admin/preview", Input{Action: "test"})
			var preview Preview
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil {
				t.Fatalf("preview: %d %s", w.Code, w.Body)
			}
			w = call("/admin/execute", map[string]string{"preview_id": preview.ID})
			if applied || (w.Code != http.StatusServiceUnavailable && w.Code != http.StatusForbidden) || len(api.kv[PreviewPrefix+preview.ID]) == 0 {
				t.Fatalf("recheck failed: status=%d applied=%t", w.Code, applied)
			}
		})
	}
}

func TestDashboardAvailabilityDuringApply(t *testing.T) {
	api := &dashboardTestAPI{admin: true, kv: map[string][]byte{}}
	feature := true
	h := Handler{
		API: api, Available: func(string) bool { return feature },
		Build: func(context.Context, string, Input) (*Preview, *model.AppError) {
			return &Preview{Changes: []Change{{Kind: "change"}}}, nil
		},
		Apply: func(ctx context.Context, _ string, _ Input, _ string, _ *Preview) map[string]any {
			if !AvailableDuringApply(ctx) {
				t.Fatal("enabled action unavailable")
			}
			api.admin = false
			if AvailableDuringApply(ctx) {
				t.Fatal("revoked administrator permission remained available")
			}
			return map[string]any{"failed": 1}
		},
	}
	r := httptest.NewRequest(http.MethodPost, "/admin/preview", bytes.NewBufferString(`{"action":"test"}`))
	r.Header.Set("Mattermost-User-Id", "admin")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var preview Preview
	if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"preview_id": preview.ID})
	r = httptest.NewRequest(http.MethodPost, "/admin/execute", bytes.NewReader(body))
	r.Header.Set("Mattermost-User-Id", "admin")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("execute: %d %s", w.Code, w.Body)
	}
}
