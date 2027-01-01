// Package reporting provides bounded channel reporting for plugin operations.
package reporting

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type Reporter struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// AuditLevelEnabled reports whether the all-events audit level is selected.
func AuditLevelEnabled(level string) bool {
	return level == "all"
}

// Debug writes structured diagnostic information to the Mattermost server log.
func Debug(api plugin.API, message string, fields ...any) {
	api.LogDebug(message, fields...)
}

// Error writes full diagnostics to the server log and safe context to the channel.
func (r *Reporter) Error(api plugin.API, botID, channelID, operation string, fields ...any) {
	logFields := append([]any(nil), fields...)
	var details []string
	for i := 0; i+1 < len(fields); i += 2 {
		name, ok := fields[i].(string)
		if !ok {
			continue
		}
		if err, ok := fields[i+1].(error); ok && err != nil {
			logFields[i+1] = err.Error()
			if name == "error" {
				var status interface{ HTTPStatus() (string, int) }
				var appErr *model.AppError
				switch {
				case errors.As(err, &status):
					source, code := status.HTTPStatus()
					if (source == "Google API" || source == "Google token endpoint" || source == "Mistral") && code >= 100 && code <= 599 {
						details = append(details, fmt.Sprintf("%s HTTP %d", source, code))
					}
				case errors.As(err, &appErr):
					if appErr.StatusCode >= 100 && appErr.StatusCode <= 599 {
						details = append(details, fmt.Sprintf("Mattermost HTTP %d", appErr.StatusCode))
					}
				}
			}
			continue
		}
		switch name {
		case "user_id", "team_id", "channel_id", "post_id", "root_id", "job_id", "usergroup", "group", "email":
			if value, ok := fields[i+1].(string); ok && safeIdentifier(value) {
				details = append(details, fmt.Sprintf("%s: `%s`", name, value))
			}
		case "entry", "added":
			if value, ok := fields[i+1].(int); ok && value >= 0 {
				details = append(details, name+": "+strconv.Itoa(value))
			}
		}
	}
	api.LogError(operation, logFields...)
	if channelID == "" || botID == "" {
		return
	}
	r.mu.Lock()
	now := time.Now()
	if r.last == nil {
		r.last = make(map[string]time.Time)
	}
	key := channelID + "\x00" + operation + "\x00" + strings.Join(details, "\x00")
	if last, ok := r.last[key]; ok && now.Sub(last) < time.Minute {
		r.mu.Unlock()
		return
	}
	for k, last := range r.last {
		if now.Sub(last) >= time.Minute {
			delete(r.last, k)
		}
	}
	if len(r.last) >= 100 {
		r.mu.Unlock()
		return
	}
	r.last[key] = now
	r.mu.Unlock()
	message := fmt.Sprintf("**Plugin error:** %s.", strings.TrimSpace(operation))
	if len(details) > 0 {
		message += " " + strings.Join(details, "; ") + "."
	}
	message += " See the server log for details."
	if _, err := api.CreatePost(&model.Post{
		UserId: botID, ChannelId: channelID,
		Message: message,
	}); err != nil {
		api.LogError("Could not post plugin error report", "operation", operation, "error", err.Error())
	}
}

func safeIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 256 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("@._+-", c)) {
			return false
		}
	}
	return true
}

func Audit(api plugin.API, botID, channelID, message string) error {
	if channelID == "" {
		return nil
	}
	if botID == "" {
		return fmt.Errorf("audit bot is unavailable")
	}
	_, err := api.CreatePost(&model.Post{UserId: botID, ChannelId: channelID, Message: message})
	if err != nil {
		return fmt.Errorf("post audit: %w", err)
	}
	return nil
}

// AuditAll posts message only when the all-events audit level is selected.
func AuditAll(api plugin.API, botID, level, channelID, message string) error {
	if !AuditLevelEnabled(level) {
		return nil
	}
	return Audit(api, botID, channelID, message)
}
