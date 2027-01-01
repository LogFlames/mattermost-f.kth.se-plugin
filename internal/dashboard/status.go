package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

// Status levels, from healthy to failing. LevelOff marks a disabled feature.
const (
	LevelOK      = "ok"
	LevelInfo    = "info"
	LevelOff     = "off"
	LevelWarning = "warning"
	LevelError   = "error"
)

// MaxStatusItems bounds one plugin's status report.
const MaxStatusItems = 50

// StatusItem is one read-only line on the dashboard status page. Values must
// be safe for system admins to view: never credentials or message contents.
type StatusItem struct {
	Label  string `json:"label"`
	Value  string `json:"value"`
	Level  string `json:"level"`
	Detail string `json:"detail,omitempty"`
}

// Feature reports whether a feature switch is on.
func Feature(label string, enabled bool) StatusItem {
	if enabled {
		return StatusItem{Label: label, Value: "On", Level: LevelOK}
	}
	return StatusItem{Label: label, Value: "Off", Level: LevelOff}
}

// Channel reports whether an optional reporting channel is configured.
func Channel(label, channelID string) StatusItem {
	if channelID == "" {
		return StatusItem{Label: label, Value: "Not configured", Level: LevelInfo}
	}
	return StatusItem{Label: label, Value: "Configured", Level: LevelOK}
}

func writeStatus(w http.ResponseWriter, items []StatusItem) {
	if items == nil {
		items = []StatusItem{}
	}
	if len(items) > MaxStatusItems {
		items = items[:MaxStatusItems]
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"version": Version, "items": items})
}

// ServeStatus serves GET /admin/status for plugins without other dashboard
// actions. It returns false when the request is for another path.
func ServeStatus(w http.ResponseWriter, r *http.Request, api plugin.API, status func(context.Context) []StatusItem) bool {
	if r.URL.Path != "/admin/status" {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(code int, message string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	userID := r.Header.Get("Mattermost-User-Id")
	switch {
	case userID == "":
		fail(http.StatusUnauthorized, "Sign in to use the admin dashboard.")
	case !api.HasPermissionTo(userID, model.PermissionManageSystem):
		fail(http.StatusForbidden, "Only system admins can access the admin dashboard.")
	case r.Method != http.MethodGet:
		w.Header().Set("Allow", http.MethodGet)
		fail(http.StatusMethodNotAllowed, "Method not allowed.")
	default:
		writeStatus(w, status(r.Context()))
	}
	return true
}

// ConfigState records the outcome of the latest configuration load so the
// status page can report invalid settings. The zero value is ready to use.
type ConfigState struct {
	mu     sync.RWMutex
	err    error
	loaded bool
}

// Record stores err (nil on success) and returns it unchanged, so it can wrap
// OnConfigurationChange's result.
func (s *ConfigState) Record(err error) error {
	s.mu.Lock()
	s.err, s.loaded = err, true
	s.mu.Unlock()
	return err
}

// StatusItem reports the latest configuration load. The error text is shown
// only to system admins and must not contain credentials.
func (s *ConfigState) StatusItem() StatusItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	switch {
	case !s.loaded:
		return StatusItem{Label: "Configuration", Value: "Not loaded", Level: LevelWarning}
	case s.err != nil:
		return StatusItem{Label: "Configuration", Value: "Invalid settings", Level: LevelError, Detail: s.err.Error()}
	default:
		return StatusItem{Label: "Configuration", Value: "Valid", Level: LevelOK}
	}
}
