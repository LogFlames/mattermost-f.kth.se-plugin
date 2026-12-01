package main

import (
	"strings"
	"sync"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type messageTestAPI struct {
	plugin.API
	reactionCalls int
}

func (a *messageTestAPI) GetReactions(string) ([]*model.Reaction, *model.AppError) {
	a.reactionCalls++
	return []*model.Reaction{{UserId: "user"}}, nil
}
func (a *messageTestAPI) GetUser(string) (*model.User, *model.AppError) {
	return &model.User{Username: "alice"}, nil
}

func TestMessageFilterOrder(t *testing.T) {
	api := &messageTestAPI{}
	p := &Plugin{configuration: &configuration{Enabled: true,
		ConvertToTextEmojies: true, JoinLeaveFree_OnOffBool: true, Reactions_OnOffBool: true,
	}}
	p.SetAPI(api)
	p.emoji_regexes = p.compileEmojiRegexes()
	p.join_leave_free_channel_ids = map[string]bool{"channel": true}

	post := &model.Post{ChannelId: "channel", RootId: "root", Type: "system_join_channel", Message: "@reactions :)"}
	if result, reason := p.MessageWillBePosted(nil, post); result != nil || reason == "" || api.reactionCalls != 0 {
		t.Fatalf("join filter did not stop reaction expansion: result=%+v reason=%q calls=%d", result, reason, api.reactionCalls)
	}
	post = &model.Post{ChannelId: "channel", RootId: "root", Message: "@reactions :)"}
	result, reason := p.MessageWillBeUpdated(nil, post, nil)
	if reason != "" || !strings.Contains(result.Message, "@alice") || !strings.Contains(result.Message, ":\u200b)") || api.reactionCalls != 1 {
		t.Fatalf("message filters not applied: result=%+v reason=%q calls=%d", result, reason, api.reactionCalls)
	}
}

func TestJoinLeaveMembershipHooks(t *testing.T) {
	p := &Plugin{configuration: &configuration{Enabled: true, JoinLeaveFree_OnOffBool: true, JoinLeaveFree_BotUserId: "selector"}, joinLeaveFreeSelector: "selector"}
	member := &model.ChannelMember{UserId: "selector", ChannelId: "channel"}
	post := &model.Post{ChannelId: "channel", Type: "system_join_channel"}
	p.UserHasJoinedChannel(nil, member, nil)
	if _, reason := p.FilterPost(post); reason == "" {
		t.Fatal("joined channel was not filtered")
	}
	p.UserHasLeftChannel(nil, member, nil)
	if result, reason := p.FilterPost(post); result == nil || reason != "" {
		t.Fatal("left channel remained filtered")
	}
}

func TestJoinLeaveHooksConcurrentWithFiltering(t *testing.T) {
	p := &Plugin{configuration: &configuration{Enabled: true, JoinLeaveFree_OnOffBool: true, JoinLeaveFree_BotUserId: "selector"}, joinLeaveFreeSelector: "selector"}
	member := &model.ChannelMember{UserId: "selector", ChannelId: "channel"}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				p.UserHasJoinedChannel(nil, member, nil)
				p.FilterPost(&model.Post{ChannelId: "channel", Type: "system_join_channel"})
				p.UserHasLeftChannel(nil, member, nil)
			}
		}()
	}
	wg.Wait()
}

type loadingChannelsAPI struct {
	plugin.API
	loading chan struct{}
	release chan struct{}
}

func (a *loadingChannelsAPI) GetTeamsForUser(string) ([]*model.Team, *model.AppError) {
	return []*model.Team{{Id: "team"}}, nil
}

func (a *loadingChannelsAPI) GetChannelsForTeamForUser(string, string, bool) ([]*model.Channel, *model.AppError) {
	close(a.loading)
	<-a.release
	return nil, nil
}

func TestJoinLeaveMembershipDuringReload(t *testing.T) {
	api := &loadingChannelsAPI{loading: make(chan struct{}), release: make(chan struct{})}
	p := &Plugin{configuration: &configuration{Enabled: true, JoinLeaveFree_OnOffBool: true}}
	p.SetAPI(api)
	done := make(chan error, 1)
	go func() {
		done <- p.JoinLeaveFree_SetupChannelIds(&configuration{Enabled: true, JoinLeaveFree_BotUserId: "selector"})
	}()
	<-api.loading
	hookDone := make(chan struct{})
	go func() {
		p.UserHasJoinedChannel(nil, &model.ChannelMember{UserId: "selector", ChannelId: "channel"}, nil)
		close(hookDone)
	}()
	close(api.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	<-hookDone
	if _, reason := p.FilterPost(&model.Post{ChannelId: "channel", Type: "system_join_channel"}); reason == "" {
		t.Fatal("membership event during reload was lost")
	}
}
