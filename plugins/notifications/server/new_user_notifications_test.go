package main

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type newUserTestAPI struct {
	plugin.API
	user      *model.User
	updated   *model.User
	getErr    *model.AppError
	updateErr *model.AppError
	logs      []string
	posts     []*model.Post
}

func (a *newUserTestAPI) GetUser(id string) (*model.User, *model.AppError) {
	if a.getErr != nil {
		return nil, a.getErr
	}
	if a.user == nil || id != a.user.Id {
		return nil, nil
	}
	return a.user, nil
}

func (a *newUserTestAPI) UpdateUser(user *model.User) (*model.User, *model.AppError) {
	if a.updateErr != nil {
		return nil, a.updateErr
	}
	a.updated = user.DeepCopy()
	return a.updated, nil
}

func (a *newUserTestAPI) LogError(message string, _ ...any) {
	a.logs = append(a.logs, message)
}

func (a *newUserTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.posts = append(a.posts, post)
	return post, nil
}

func TestNewUserNotifications(t *testing.T) {
	api := &newUserTestAPI{user: &model.User{
		Id: "user", FirstName: "Alice", NotifyProps: model.StringMap{
			model.DesktopNotifyProp: "mention", model.PushNotifyProp: "mention",
			model.ChannelMentionsNotifyProp: "false", model.FirstNameNotifyProp: "false",
			model.EmailNotifyProp: "false", model.MentionKeysNotifyProp: "alice,custom",
		},
	}}
	p := &Plugin{config: configuration{NewUserNotificationsEnabled: true}}
	p.SetAPI(api)
	event := &model.User{Id: "user", FirstName: "stale"}
	p.UserHasBeenCreated(nil, event)

	if api.updated == nil {
		t.Fatal("expected user notification update")
	}
	want := model.StringMap{
		model.DesktopNotifyProp: "all", model.DesktopThreadsNotifyProp: "all",
		model.PushNotifyProp: "all", model.PushStatusNotifyProp: "online",
		model.PushThreadsNotifyProp: "all", model.ChannelMentionsNotifyProp: "true",
		model.FirstNameNotifyProp: "true", model.EmailNotifyProp: "false",
		model.MentionKeysNotifyProp: "alice,custom",
	}
	if !reflect.DeepEqual(api.updated.NotifyProps, want) {
		t.Errorf("notification properties = %#v, want %#v", api.updated.NotifyProps, want)
	}
	if api.updated.FirstName != "Alice" || api.user.NotifyProps[model.DesktopNotifyProp] != "mention" {
		t.Error("must use the current user without mutating the API's user object")
	}
}

func TestNewUserNotificationsDisabledAndBots(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		user    *model.User
	}{
		{"disabled", false, &model.User{Id: "user"}},
		{"nil user", true, nil},
		{"bot", true, &model.User{Id: "bot", IsBot: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Plugin{config: configuration{NewUserNotificationsEnabled: tc.enabled}}
			p.UserHasBeenCreated(nil, tc.user)
		})
	}
}

func TestNewUserNotificationsReportsFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		api  *newUserTestAPI
	}{
		{"get error", &newUserTestAPI{getErr: &model.AppError{StatusCode: http.StatusInternalServerError}}},
		{"missing user", &newUserTestAPI{}},
		{"update error", &newUserTestAPI{user: &model.User{Id: "user"}, updateErr: &model.AppError{StatusCode: http.StatusInternalServerError}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Plugin{config: configuration{NewUserNotificationsEnabled: true, ErrorChannelID: "errors"}, botID: "bot"}
			p.SetAPI(tc.api)
			p.UserHasBeenCreated(nil, &model.User{Id: "user"})
			if len(tc.api.logs) != 1 || tc.api.updated != nil {
				t.Fatalf("expected reported failure without update, got logs %v and update %v", tc.api.logs, tc.api.updated)
			}
			if len(tc.api.posts) != 1 || tc.api.posts[0].ChannelId != "errors" ||
				tc.api.posts[0].UserId != "bot" || !strings.Contains(tc.api.posts[0].Message, "user_id: `user`") {
				t.Fatalf("expected actionable error channel report, got %#v", tc.api.posts)
			}
		})
	}
}
