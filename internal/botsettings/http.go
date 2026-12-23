// Package botsettings serves read-only settings to explicitly authorized bots.
package botsettings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/mattermost/mattermost/server/public/model"
)

type BotAPI interface {
	GetUser(string) (*model.User, *model.AppError)
	GetBot(string, bool) (*model.Bot, *model.AppError)
}

// ValidateBot never creates, adopts, or changes an account.
func ValidateBot(api BotAPI, id string) error {
	if !model.IsValidId(id) {
		return fmt.Errorf("bot account requires a valid user ID")
	}
	user, appErr := api.GetUser(id)
	if appErr != nil {
		return fmt.Errorf("get bot user %s: %w", id, appErr)
	}
	if user == nil || user.Id != id || user.DeleteAt != 0 || !user.IsBot {
		return fmt.Errorf("user %s is not an active bot", id)
	}
	bot, appErr := api.GetBot(id, false)
	if appErr != nil {
		return fmt.Errorf("get bot account %s: %w", id, appErr)
	}
	if bot == nil || bot.UserId != id || bot.DeleteAt != 0 {
		return fmt.Errorf("bot account %s is unavailable", id)
	}
	return nil
}

// Endpoint is a snapshot of one consumer's authorization and settings provider.
type Endpoint struct {
	BotID       string
	Settings    func(context.Context) (any, error)
	Unavailable error
}

type Handler struct {
	API         BotAPI
	Routes      map[string]func() Endpoint
	ReportError func(error)
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	route, ok := h.Routes[r.URL.Path]
	if !ok {
		h.writeError(w, http.StatusNotFound, "Settings endpoint not found.")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		h.writeError(w, http.StatusMethodNotAllowed, "Only GET is supported.")
		return
	}
	userID := r.Header.Get("Mattermost-User-ID")
	if userID == "" {
		h.writeError(w, http.StatusUnauthorized, "Authentication required.")
		return
	}
	endpoint := route()
	if endpoint.Unavailable != nil {
		h.ReportError(endpoint.Unavailable)
		h.writeError(w, http.StatusServiceUnavailable, "Bot settings are unavailable. See the server log.")
		return
	}
	if endpoint.BotID == "" {
		h.ReportError(fmt.Errorf("settings endpoint %s has no configured bot", r.URL.Path))
		h.writeError(w, http.StatusServiceUnavailable, "Bot account is not configured.")
		return
	}
	if userID != endpoint.BotID {
		h.writeError(w, http.StatusForbidden, "Only the configured bot may read these settings.")
		return
	}
	if err := ValidateBot(h.API, endpoint.BotID); err != nil {
		h.ReportError(err)
		h.writeError(w, http.StatusServiceUnavailable, "Configured bot account is unavailable.")
		return
	}
	settings, err := endpoint.Settings(r.Context())
	if err != nil {
		h.ReportError(err)
		h.writeError(w, http.StatusInternalServerError, "Could not resolve settings. See the server log.")
		return
	}
	// Encode before writing headers so a provider failure cannot return partial settings.
	data, err := json.Marshal(settings)
	if err != nil {
		h.ReportError(fmt.Errorf("encode bot settings: %w", err))
		h.writeError(w, http.StatusInternalServerError, "Could not encode settings. See the server log.")
		return
	}
	if _, err := w.Write(data); err != nil {
		h.ReportError(fmt.Errorf("write bot settings: %w", err))
	}
}

func (h Handler) writeError(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{message}); err != nil {
		h.ReportError(fmt.Errorf("write settings error response: %w", err))
	}
}
