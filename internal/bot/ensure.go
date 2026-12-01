package bot

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

func Ensure(api plugin.API, desired model.Bot) (*model.Bot, error) {
	lock, err := cluster.NewMutex(api, "bot_setup_"+desired.Username)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := lock.LockWithContext(ctx); err != nil {
		return nil, fmt.Errorf("lock bot setup: %w", err)
	}
	defer lock.Unlock()

	desired.OwnerId = api.GetPluginID()
	user, appErr := api.GetUserByUsername(desired.Username)
	var existing *model.Bot
	switch {
	case appErr == nil:
		if user == nil || !user.IsBot {
			return nil, fmt.Errorf("bot username %q belongs to a non-bot user", desired.Username)
		}
		existing, appErr = api.GetBot(user.Id, true)
	case appErr.StatusCode == http.StatusNotFound:
		existing, appErr = api.CreateBot(&desired)
	default:
		return nil, fmt.Errorf("look up bot %q: %w", desired.Username, appErr)
	}
	if appErr != nil {
		return nil, fmt.Errorf("ensure bot %q: %w", desired.Username, appErr)
	}
	if existing == nil || existing.OwnerId != desired.OwnerId {
		return nil, fmt.Errorf("bot %q is not owned by this plugin", desired.Username)
	}
	if existing.DeleteAt != 0 {
		existing, appErr = api.UpdateBotActive(existing.UserId, true)
		if appErr != nil {
			return nil, fmt.Errorf("activate bot %q: %w", desired.Username, appErr)
		}
		if existing == nil {
			return nil, fmt.Errorf("activate bot %q returned no bot", desired.Username)
		}
	}
	return existing, nil
}
