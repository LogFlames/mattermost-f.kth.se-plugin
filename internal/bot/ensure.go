package bot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

func Ensure(api plugin.API, desired model.Bot) (*model.Bot, error) {
	return ensure(api, desired, false)
}

// EnsureAllowExisting reuses an active bot regardless of its owner; foreign bots are not modified.
func EnsureAllowExisting(api plugin.API, desired model.Bot) (*model.Bot, error) {
	return ensure(api, desired, true)
}

// EnsureSystemAdmin ensures a bot owned by this plugin and grants it the system administrator role.
func EnsureSystemAdmin(api plugin.API, desired model.Bot) (*model.Bot, error) {
	account, err := ensure(api, desired, false)
	if err != nil {
		return nil, err
	}
	user, appErr := api.GetUser(account.UserId)
	if appErr != nil || user == nil {
		return nil, fmt.Errorf("load bot %q user: %v", desired.Username, appErr)
	}
	roles := strings.Fields(user.GetRawRoles())
	if !slices.Contains(roles, model.SystemAdminRoleId) {
		roles = append(roles, model.SystemAdminRoleId)
		if _, appErr = api.UpdateUserRoles(user.Id, strings.Join(roles, " ")); appErr != nil {
			return nil, fmt.Errorf("grant bot %q system administrator role: %w", desired.Username, appErr)
		}
	}
	return account, nil
}

func ensure(api plugin.API, desired model.Bot, allowExisting bool) (*model.Bot, error) {
	if api == nil || strings.TrimSpace(desired.Username) == "" {
		return nil, errors.New("bot setup requires an API and a username")
	}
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
	if existing == nil {
		return nil, fmt.Errorf("ensure bot %q returned no bot", desired.Username)
	}
	if existing.OwnerId != desired.OwnerId {
		if allowExisting {
			if existing.DeleteAt != 0 {
				return nil, fmt.Errorf("bot %q is inactive and not owned by this plugin; ask its owner to reactivate it", desired.Username)
			}
			return existing, nil
		}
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
	if existing.DisplayName != desired.DisplayName || existing.Description != desired.Description {
		existing, appErr = api.PatchBot(existing.UserId, &model.BotPatch{
			DisplayName: &desired.DisplayName,
			Description: &desired.Description,
		})
		if appErr != nil {
			return nil, fmt.Errorf("update bot %q: %w", desired.Username, appErr)
		}
		if existing == nil {
			return nil, fmt.Errorf("update bot %q returned no bot", desired.Username)
		}
	}
	return existing, nil
}
