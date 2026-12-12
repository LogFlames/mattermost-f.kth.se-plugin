package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

type activationTestAPI struct {
	newUserTestAPI
	bots         map[string]*model.Bot
	teamsForUser string
}

func (a *activationTestAPI) GetPluginID() string                         { return "notifications" }
func (a *activationTestAPI) KVList(int, int) ([]string, *model.AppError) { return nil, nil }
func (a *activationTestAPI) KVSetWithOptions(string, []byte, model.PluginKVSetOptions) (bool, *model.AppError) {
	return true, nil
}
func (a *activationTestAPI) GetUserByUsername(username string) (*model.User, *model.AppError) {
	if account := a.bots[username]; account != nil {
		return &model.User{Id: account.UserId, IsBot: true}, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *activationTestAPI) GetBot(id string, _ bool) (*model.Bot, *model.AppError) {
	for _, account := range a.bots {
		if account.UserId == id {
			return account, nil
		}
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *activationTestAPI) CreateBot(account *model.Bot) (*model.Bot, *model.AppError) {
	created := *account
	created.UserId = account.Username
	a.bots[created.Username] = &created
	return &created, nil
}
func (a *activationTestAPI) HasPermissionTo(_ string, permission *model.Permission) bool {
	return permission == model.PermissionManageSystem
}
func (a *activationTestAPI) GetTeamsForUser(userID string) ([]*model.Team, *model.AppError) {
	a.teamsForUser = userID
	return nil, nil
}

func TestActivationSeparatesReportingAndSelectorBots(t *testing.T) {
	selector := &model.Bot{Username: "notification-free-bot", UserId: "selector", OwnerId: "other", DisplayName: "Original"}
	api := &activationTestAPI{
		newUserTestAPI: newUserTestAPI{getErr: &model.AppError{StatusCode: http.StatusInternalServerError}},
		bots:           map[string]*model.Bot{selector.Username: selector},
	}
	p := &Plugin{config: configuration{NewUserNotificationsEnabled: true, ErrorChannelID: "errors"}}
	p.SetAPI(api)
	if err := p.OnActivate(); err != nil {
		t.Fatalf("activate notifications: %v", err)
	}
	defer p.OnDeactivate()

	reporter := api.bots["f.kth.se-notifications-bot"]
	if reporter == nil || reporter.OwnerId != api.GetPluginID() || p.botID != reporter.UserId {
		t.Fatalf("reporting bot was not created: %+v", reporter)
	}
	if selector.OwnerId != "other" || selector.DisplayName != "Original" {
		t.Fatalf("existing selector bot was modified: %+v", selector)
	}
	muted := api.bots["muted-channel-bot"]
	if muted == nil || muted.DisplayName != "Muted channel (if I am admin)" || muted.OwnerId != api.GetPluginID() {
		t.Fatalf("muted-channel bot was not created: %+v", muted)
	}
	request := httptest.NewRequest(http.MethodGet, "/notification-free-channels", nil)
	request.Header.Set("Mattermost-User-Id", "admin")
	response := httptest.NewRecorder()
	p.ServeHTTP(nil, response, request)
	if response.Code != http.StatusOK || api.teamsForUser != selector.UserId {
		t.Fatalf("channel lookup used %q, status %d", api.teamsForUser, response.Code)
	}
	p.UserHasBeenCreated(nil, &model.User{Id: "user"})
	if len(api.posts) != 1 || api.posts[0].UserId != reporter.UserId || api.posts[0].ChannelId != "errors" {
		t.Fatalf("new-user error report: %#v", api.posts)
	}
}

func TestActivationRejectsForeignReportingBot(t *testing.T) {
	api := &activationTestAPI{bots: map[string]*model.Bot{
		"f.kth.se-notifications-bot": {UserId: "foreign", OwnerId: "other"},
	}}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnActivate(); err == nil {
		t.Fatal("expected activation to reject a reporting bot owned by another plugin")
	}
	if p.botID != "" || p.notificationFree != nil {
		t.Fatal("failed activation left bot or feature initialized")
	}
}
