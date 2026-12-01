// Package reporting provides bounded channel reporting for plugin operations.
package reporting

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type Settings struct {
	Enabled        bool
	ErrorChannelID string
	AuditChannelID string
}

type Reporter struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// Debug writes structured diagnostic information to the Mattermost server log.
func Debug(api plugin.API, message string, fields ...any) {
	api.LogDebug(message, fields...)
}

// Error writes full diagnostic details to the server log and only the
// operation name to the channel, where API errors might expose credentials.
func (r *Reporter) Error(api plugin.API, botID, channelID, operation string, fields ...any) {
	api.LogError(operation, fields...)
	if channelID == "" || botID == "" {
		return
	}
	r.mu.Lock()
	now := time.Now()
	if r.last == nil {
		r.last = make(map[string]time.Time)
	}
	key := channelID + "\x00" + operation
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
	if _, err := api.CreatePost(&model.Post{
		UserId: botID, ChannelId: channelID,
		Message: fmt.Sprintf("**Plugin error:** %s. See the server log for details.", strings.TrimSpace(operation)),
	}); err != nil {
		api.LogError("Could not post plugin error report", "operation", operation, "error", err.Error())
	}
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
