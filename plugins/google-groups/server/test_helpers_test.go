package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type categoryTestAPI struct {
	plugin.API
	kv          map[string][]byte
	channel     model.Channel
	channels    map[string]model.Channel
	user        *model.User
	adminTeam   string
	failSave    bool
	failChannel string
	reports     []*model.Post
	recipients  []string
}

func testAppError(status int) *model.AppError {
	return &model.AppError{StatusCode: status, Message: "test error"}
}
func (a *categoryTestAPI) LogError(string, ...any) {}
func (a *categoryTestAPI) GetPluginID() string     { return "plugin-id" }
func (a *categoryTestAPI) HasPermissionToTeam(userID, teamID string, permission *model.Permission) bool {
	return userID == "admin" && teamID == a.adminTeam && permission == model.PermissionManageTeam
}
func (a *categoryTestAPI) SendEphemeralPost(userID string, post *model.Post) *model.Post {
	a.recipients = append(a.recipients, userID)
	a.reports = append(a.reports, post)
	return post
}
func (a *categoryTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	return bytes.Clone(a.kv[key]), nil
}
func (a *categoryTestAPI) KVSet(key string, value []byte) *model.AppError {
	if a.failSave {
		return testAppError(http.StatusInternalServerError)
	}
	a.kv[key] = bytes.Clone(value)
	return nil
}
func (a *categoryTestAPI) KVSetWithOptions(key string, value []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
	if options.Atomic && !bytes.Equal(a.kv[key], options.OldValue) {
		return false, nil
	}
	if value == nil {
		delete(a.kv, key)
	} else {
		a.kv[key] = bytes.Clone(value)
	}
	return true, nil
}
func (a *categoryTestAPI) KVDelete(key string) *model.AppError {
	delete(a.kv, key)
	return nil
}
func (a *categoryTestAPI) KVList(page, perPage int) ([]string, *model.AppError) {
	keys := make([]string, 0, len(a.kv))
	for key := range a.kv {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys[min(page*perPage, len(keys)):min((page+1)*perPage, len(keys))], nil
}
func (a *categoryTestAPI) GetChannel(id string) (*model.Channel, *model.AppError) {
	if id == a.failChannel {
		return nil, testAppError(http.StatusInternalServerError)
	}
	if id == a.channel.Id {
		channel := a.channel
		return &channel, nil
	}
	if channel, ok := a.channels[id]; ok {
		return &channel, nil
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *categoryTestAPI) GetUser(string) (*model.User, *model.AppError) {
	user := *a.user
	return &user, nil
}

type defaultChannelTestAPI struct {
	*categoryTestAPI
	settings map[string]any
}

func (a *defaultChannelTestAPI) LoadPluginConfiguration(target any) error {
	data, err := json.Marshal(a.settings)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func newDefaultChannelTestPlugin(t *testing.T) (*Plugin, *defaultChannelTestAPI) {
	t.Helper()
	api := &defaultChannelTestAPI{
		categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}, adminTeam: "team", channels: map[string]model.Channel{}},
		settings:        map[string]any{"enabled": true, "groupmanagementenabled": true, "channelsyncenabled": true, "usergroupsyncenabled": true},
	}
	p := &Plugin{pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	return p, api
}
