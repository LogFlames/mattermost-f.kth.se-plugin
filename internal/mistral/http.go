package mistral

import (
	"encoding/json"
	"net/http"

	"github.com/mattermost/mattermost/server/public/model"
)

type modelAuthorizer interface {
	HasPermissionTo(string, *model.Permission) bool
}

// ServeModels exposes the model list to authenticated system managers.
func ServeModels(api modelAuthorizer, apiKey string, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	userID := r.Header.Get("Mattermost-User-Id")
	if userID == "" {
		fail(http.StatusUnauthorized, "Sign in to view Mistral models.")
		return
	}
	if !api.HasPermissionTo(userID, model.PermissionManageSystem) {
		fail(http.StatusForbidden, "Only system admins can view Mistral models.")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		fail(http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	models, err := NewClient(apiKey, ModelSettings{}).Models(r.Context())
	if err != nil {
		fail(http.StatusBadGateway, err.Error())
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
}
