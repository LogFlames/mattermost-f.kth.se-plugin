package main

import (
	"fmt"

	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Plugin) handleNewUserNotifications(user *model.User) {
	p.mu.RLock()
	enabled := p.config.NewUserNotificationsEnabled
	p.mu.RUnlock()
	if !enabled || user == nil || user.IsBot {
		return
	}

	if err := p.setNewUserNotifications(user.Id); err != nil {
		p.mu.RLock()
		botID, errorChannelID := p.botID, p.config.ErrorChannelID
		p.mu.RUnlock()
		p.reporter.Error(p.API, botID, errorChannelID, "Could not set new user notification defaults", "user_id", user.Id, "error", err)
	}
}

func (p *Plugin) setNewUserNotifications(userID string) error {
	user, err := p.API.GetUser(userID)
	if err != nil {
		return fmt.Errorf("get user: %w", err)
	}
	if user == nil {
		return fmt.Errorf("get user: empty result")
	}
	user = user.DeepCopy()
	if user.NotifyProps == nil {
		user.NotifyProps = make(model.StringMap)
	}
	user.NotifyProps[model.ChannelMentionsNotifyProp] = "true"
	user.NotifyProps[model.FirstNameNotifyProp] = "true"
	user.NotifyProps[model.DesktopNotifyProp] = model.UserNotifyAll
	user.NotifyProps[model.DesktopThreadsNotifyProp] = model.UserNotifyAll
	user.NotifyProps[model.PushNotifyProp] = model.UserNotifyAll
	user.NotifyProps[model.PushStatusNotifyProp] = model.StatusOnline
	user.NotifyProps[model.PushThreadsNotifyProp] = model.UserNotifyAll
	if _, err := p.API.UpdateUser(user); err != nil {
		return fmt.Errorf("update user: %w", err)
	}
	return nil
}
