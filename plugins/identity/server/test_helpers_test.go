package main

import (
	"net/http"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type adminTestAPI struct {
	plugin.API
	users       []*model.User
	systemAdmin bool
	auditPosts  []*model.Post
}

func (a *adminTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.auditPosts = append(a.auditPosts, post)
	return post, nil
}

func testAppError(status int) *model.AppError {
	return &model.AppError{StatusCode: status, Message: "test error"}
}

func newAdminTestPlugin(t *testing.T) (*Plugin, *adminTestAPI) {
	t.Helper()
	api := &adminTestAPI{
		systemAdmin: true,
		users: []*model.User{
			{Id: "admin", Username: "admin"},
			{Id: "existing", Username: "existing"},
			{Id: "new", Username: "new"},
			{Id: "deleted", Username: "deleted", DeleteAt: 1},
		},
	}
	p := &Plugin{pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	return p, api
}

func (a *adminTestAPI) HasPermissionTo(userID string, permission *model.Permission) bool {
	return (userID == "admin" || userID == "other-admin") && a.systemAdmin && permission == model.PermissionManageSystem
}
func (a *adminTestAPI) GetConfig() *model.Config {
	return &model.Config{PluginSettings: model.PluginSettings{Plugins: map[string]map[string]any{
		"se.fysiksektionen.mattermost.admin-dashboard": {"Enabled": true},
	}}}
}
func (a *adminTestAPI) GetUser(id string) (*model.User, *model.AppError) {
	for _, user := range a.users {
		if user != nil && user.Id == id {
			return user, nil
		}
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *adminTestAPI) GetUserByEmail(email string) (*model.User, *model.AppError) {
	for _, user := range a.users {
		if user != nil && user.Email == email {
			return user, nil
		}
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *adminTestAPI) GetUserByUsername(username string) (*model.User, *model.AppError) {
	for _, user := range a.users {
		if user != nil && user.Username == username {
			return user, nil
		}
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *adminTestAPI) UpdateUser(user *model.User) (*model.User, *model.AppError) {
	for i, existing := range a.users {
		if existing != nil && existing.Id == user.Id {
			a.users[i] = user
			return user, nil
		}
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *adminTestAPI) UpdateUserAuth(userID string, auth *model.UserAuth) (*model.UserAuth, *model.AppError) {
	for _, user := range a.users {
		if user != nil && user.Id == userID {
			user.AuthService, user.AuthData = auth.AuthService, auth.AuthData
			return auth, nil
		}
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *adminTestAPI) LogError(string, ...any) {}
