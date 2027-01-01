// Package dashboard implements the shared, user-bound preview protocol.
package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/httputil"
	"net/http"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const PreviewPrefix = "admin_preview_"
const Version = 1

type Input struct {
	Action    string `json:"action"`
	TeamID    string `json:"team_id"`
	ChannelID string `json:"channel_id"`
	Email     string `json:"email"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Name      string `json:"name,omitempty"`
	// Params carries action-specific values; owners validate the keys they use.
	Params map[string]string `json:"params,omitempty"`
}

// Param returns a trimmed action-specific parameter.
func (i Input) Param(key string) string {
	return strings.TrimSpace(i.Params[key])
}

// SecretsResultKey holds values, such as generated passwords, that are shown
// to the requester once and never audited or logged.
const SecretsResultKey = "secrets"

// Secret is a value returned to the requester only.
type Secret struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type Change struct {
	Kind      string `json:"kind"`
	UserID    string `json:"user_id,omitempty"`
	Username  string `json:"username,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
	Channel   string `json:"channel,omitempty"`
	Before    string `json:"before"`
	After     string `json:"after"`
}

type Preview struct {
	ID        string   `json:"id,omitempty"`
	ExpiresAt int64    `json:"expires_at,omitempty"`
	Summary   string   `json:"summary"`
	Warnings  []string `json:"warnings"`
	Changes   []Change `json:"changes"`
}

type Plan struct {
	UserID      string `json:"user_id"`
	ExpiresAt   int64  `json:"expires_at"`
	Input       Input  `json:"input"`
	Fingerprint string `json:"fingerprint"`
}

func Fingerprint(preview *Preview) string {
	copy := *preview
	copy.ID, copy.ExpiresAt = "", 0
	data, _ := json.Marshal(copy)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

type Handler struct {
	API       plugin.API
	Actions   []string
	Options   func(context.Context, string, string) (map[string]any, *model.AppError)
	Build     func(context.Context, string, Input) (*Preview, *model.AppError)
	Apply     func(context.Context, string, Input, string, *Preview) map[string]any
	Lock      func(context.Context, Input) (func(), *model.AppError)
	Password  func(Input) bool
	Available func(string) bool
	Report    func(string)
	Audit     func(string)
	// Status reports read-only operational state for the dashboard status page.
	Status func(context.Context) []StatusItem
}

type availabilityKey struct{}

// AvailableDuringApply rechecks the dashboard and owning feature during bulk work.
func AvailableDuringApply(ctx context.Context) bool {
	check, ok := ctx.Value(availabilityKey{}).(func() bool)
	return !ok || check()
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, message string) {
		if status >= 500 && message != "This feature is disabled." && h.Report != nil {
			h.Report(message)
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	userID := r.Header.Get("Mattermost-User-Id")
	if userID == "" {
		fail(http.StatusUnauthorized, "Sign in to use the admin dashboard.")
		return
	}
	if !h.API.HasPermissionTo(userID, model.PermissionManageSystem) {
		fail(http.StatusForbidden, "Only system admins can access the admin dashboard.")
		return
	}
	if r.URL.Path == "/admin/capabilities" && r.Method == http.MethodGet {
		actions := []string{}
		for _, action := range h.Actions {
			if h.Available == nil || h.Available(action) {
				actions = append(actions, action)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"version": Version, "actions": actions})
		return
	}
	if r.URL.Path == "/admin/status" && r.Method == http.MethodGet && h.Status != nil {
		writeStatus(w, h.Status(r.Context()))
		return
	}
	if r.URL.Path == "/admin/options" && r.Method == http.MethodGet {
		options, err := h.Options(r.Context(), userID, r.URL.Query().Get("team_id"))
		if err != nil {
			fail(err.StatusCode, err.DetailedError)
			return
		}
		_ = json.NewEncoder(w).Encode(options)
		return
	}
	if r.URL.Path != "/admin/preview" && r.URL.Path != "/admin/execute" {
		fail(http.StatusNotFound, "Not found.")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		fail(http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	var request struct {
		Input
		PreviewID string `json:"preview_id"`
		Password  string `json:"password"`
	}
	if err := httputil.DecodeStrict(http.MaxBytesReader(w, r.Body, 64<<10), &request); err != nil {
		fail(http.StatusBadRequest, "Invalid dashboard request.")
		return
	}
	if r.URL.Path == "/admin/preview" {
		if h.Available != nil && !h.Available(request.Input.Action) {
			fail(http.StatusServiceUnavailable, "This feature is disabled.")
			return
		}
		preview, err := h.Build(r.Context(), userID, request.Input)
		if err != nil {
			fail(err.StatusCode, err.DetailedError)
			return
		}
		preview.ID = model.NewId()
		preview.ExpiresAt = time.Now().Add(5 * time.Minute).UnixMilli()
		data, marshalErr := json.Marshal(Plan{UserID: userID, ExpiresAt: preview.ExpiresAt, Input: request.Input, Fingerprint: Fingerprint(preview)})
		if marshalErr != nil {
			fail(http.StatusInternalServerError, "Could not encode the preview. Nothing was changed.")
			return
		}
		if err := h.API.KVSetWithExpiry(PreviewPrefix+preview.ID, data, 300); err != nil {
			fail(http.StatusInternalServerError, "Could not save the preview. Nothing was changed.")
			return
		}
		_ = json.NewEncoder(w).Encode(preview)
		return
	}
	if !model.IsValidId(request.PreviewID) {
		fail(http.StatusBadRequest, "Review a preview before applying changes.")
		return
	}
	key := PreviewPrefix + request.PreviewID
	data, appErr := h.API.KVGet(key)
	if appErr != nil {
		fail(http.StatusInternalServerError, "Could not load the preview.")
		return
	}
	var saved Plan
	if json.Unmarshal(data, &saved) != nil || saved.UserID != userID || time.Now().UnixMilli() >= saved.ExpiresAt {
		fail(http.StatusConflict, "This preview expired or belongs to another user. Generate a new preview.")
		return
	}
	if h.Available != nil && !h.Available(saved.Input.Action) {
		fail(http.StatusServiceUnavailable, "This feature is disabled.")
		return
	}
	if h.Lock != nil {
		unlock, err := h.Lock(r.Context(), saved.Input)
		if err != nil {
			fail(err.StatusCode, err.DetailedError)
			return
		}
		if unlock != nil {
			defer unlock()
		}
	}
	preview, err := h.Build(r.Context(), userID, saved.Input)
	if err != nil {
		fail(err.StatusCode, err.DetailedError)
		return
	}
	if Fingerprint(preview) != saved.Fingerprint {
		fail(http.StatusConflict, "The affected state changed. Nothing was applied. Generate a new preview.")
		return
	}
	if h.Password != nil && h.Password(saved.Input) && strings.TrimSpace(request.Password) == "" {
		fail(http.StatusBadRequest, "Enter the required password before applying.")
		return
	}
	if h.Available != nil && !h.Available(saved.Input.Action) {
		fail(http.StatusServiceUnavailable, "This feature is disabled.")
		return
	}
	if !h.API.HasPermissionTo(userID, model.PermissionManageSystem) {
		fail(http.StatusForbidden, "Only system admins can access the admin dashboard.")
		return
	}
	if time.Now().UnixMilli() >= saved.ExpiresAt {
		fail(http.StatusConflict, "This preview expired or belongs to another user. Generate a new preview.")
		return
	}
	consumed, consumeErr := h.API.KVSetWithOptions(key, nil, model.PluginKVSetOptions{Atomic: true, OldValue: data})
	if consumeErr != nil {
		fail(http.StatusInternalServerError, "Could not consume the preview. Nothing was changed.")
		return
	}
	if !consumed {
		fail(http.StatusConflict, "This preview was already used. Generate a new preview before retrying.")
		return
	}
	ctx := context.WithValue(r.Context(), availabilityKey{}, func() bool {
		return h.API.HasPermissionTo(userID, model.PermissionManageSystem) &&
			(h.Available == nil || h.Available(saved.Input.Action))
	})
	result := h.Apply(ctx, userID, saved.Input, request.Password, preview)
	logged := result
	if _, ok := result[SecretsResultKey]; ok {
		logged = make(map[string]any, len(result))
		for key, value := range result {
			if key != SecretsResultKey {
				logged[key] = value
			}
		}
	}
	if h.Audit != nil {
		details, err := json.Marshal(struct {
			Actor   string         `json:"actor"`
			Action  string         `json:"action"`
			Team    string         `json:"team_id,omitempty"`
			Changes []Change       `json:"changes"`
			Result  map[string]any `json:"result"`
		}{userID, saved.Input.Action, saved.Input.TeamID, preview.Changes, logged})
		if err != nil {
			if h.Report != nil {
				h.Report("Could not encode dashboard audit")
			}
		} else if len(details) > 12000 {
			h.Audit(fmt.Sprintf("Dashboard action %s by %s: %d reviewed changes; result: %v", saved.Input.Action, userID, len(preview.Changes), logged))
		} else {
			h.Audit("Dashboard action:\n```json\n" + string(details) + "\n```")
		}
	}
	h.API.LogInfo("Admin dashboard action applied", "action", saved.Input.Action, "requester_id", userID, "team_id", saved.Input.TeamID, "result", logged)
	_ = json.NewEncoder(w).Encode(result)
}
