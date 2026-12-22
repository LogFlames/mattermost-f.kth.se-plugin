package main

import (
	"sync"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type policyTestAPI struct {
	plugin.API
	member model.ChannelMember
}

func (a *policyTestAPI) GetChannelMember(_, _ string) (*model.ChannelMember, *model.AppError) {
	return &a.member, nil
}

func (a *policyTestAPI) UpdateChannelMemberNotifications(_, _ string, props map[string]string) (*model.ChannelMember, *model.AppError) {
	a.member.NotifyProps = props
	return &a.member, nil
}

func TestChannelPoliciesPreserveEachOthersPreferences(t *testing.T) {
	p := &Plugin{config: configuration{NotificationFreeEnabled: true, MutedChannelEnabled: true}}
	api := &policyTestAPI{member: model.ChannelMember{NotifyProps: map[string]string{"custom": "keep"}}}
	free := p.notificationFreeDefinition()
	muted := p.mutedChannelDefinition()
	var wg sync.WaitGroup
	for _, update := range []func(plugin.API, string, string, bool) *model.AppError{free.UpdateMember, muted.UpdateMember} {
		wg.Add(1)
		go func(update func(plugin.API, string, string, bool) *model.AppError) {
			defer wg.Done()
			if err := update(api, "channel", "user", true); err != nil {
				t.Error(err)
			}

		}(update)
	}
	wg.Wait()
	props := api.member.NotifyProps
	if props["custom"] != "keep" || props[model.MarkUnreadNotifyProp] != model.ChannelMarkUnreadMention ||
		props[model.DesktopNotifyProp] != model.ChannelNotifyMention || props[model.PushNotifyProp] != model.ChannelNotifyMention ||
		props[model.DesktopThreadsNotifyProp] != model.ChannelNotifyAll || props[model.PushThreadsNotifyProp] != model.ChannelNotifyAll {
		t.Fatalf("policies lost preferences: %#v", props)
	}
	if err := muted.UpdateMember(api, "channel", "user", false); err != nil {
		t.Fatal(err)
	}
	if api.member.NotifyProps[model.MarkUnreadNotifyProp] != model.ChannelMarkUnreadAll ||
		api.member.NotifyProps[model.DesktopNotifyProp] != model.ChannelNotifyMention {
		t.Fatalf("unmute changed other preferences: %#v", api.member.NotifyProps)
	}
}

func TestDisabledPolicyDoesNotRunAfterWaitingForUpdateLock(t *testing.T) {
	p := &Plugin{config: configuration{MutedChannelEnabled: true}}
	api := &policyTestAPI{member: model.ChannelMember{NotifyProps: map[string]string{model.MarkUnreadNotifyProp: model.ChannelMarkUnreadAll}}}
	lock := p.notificationLock("channel", "user")
	lock.Lock()
	result := make(chan *model.AppError, 1)
	go func() {
		result <- p.mutedChannelDefinition().UpdateMember(api, "channel", "user", true)
	}()
	p.mu.Lock()
	p.config.MutedChannelEnabled = false
	p.mu.Unlock()
	lock.Unlock()
	if err := <-result; err == nil {
		t.Fatal("disabled policy succeeded")
	}
	if api.member.NotifyProps[model.MarkUnreadNotifyProp] != model.ChannelMarkUnreadAll {
		t.Fatal("disabled policy changed the channel")
	}
}
