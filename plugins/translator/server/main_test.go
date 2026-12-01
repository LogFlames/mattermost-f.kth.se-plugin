package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type translatorTestAPI struct {
	plugin.API
	user   *model.User
	bot    *model.Bot
	config configuration
}

func (a *translatorTestAPI) GetPluginID() string     { return "translator" }
func (a *translatorTestAPI) LogError(string, ...any) {}
func (a *translatorTestAPI) KVSetWithOptions(string, []byte, model.PluginKVSetOptions) (bool, *model.AppError) {
	return true, nil
}
func (a *translatorTestAPI) GetUserByUsername(string) (*model.User, *model.AppError) {
	if a.user == nil {
		return nil, &model.AppError{StatusCode: http.StatusNotFound}
	}
	return a.user, nil
}
func (a *translatorTestAPI) GetBot(string, bool) (*model.Bot, *model.AppError) {
	return a.bot, nil
}
func (a *translatorTestAPI) CreateBot(bot *model.Bot) (*model.Bot, *model.AppError) {
	a.bot = bot
	a.bot.UserId = "bot"
	return a.bot, nil
}
func (a *translatorTestAPI) UpdateBotActive(string, bool) (*model.Bot, *model.AppError) {
	a.bot.DeleteAt = 0
	return a.bot, nil
}
func (a *translatorTestAPI) LoadPluginConfiguration(target any) error {
	*target.(*configuration) = a.config
	return nil
}
func (a *translatorTestAPI) HasPermissionTo(user string, permission *model.Permission) bool {
	return user == "system-admin" && permission == model.PermissionManageSystem
}

func TestTranslatorBotOwnership(t *testing.T) {
	for _, tc := range []struct {
		name    string
		user    *model.User
		bot     *model.Bot
		wantErr bool
	}{
		{name: "new"},
		{name: "existing", user: &model.User{Id: "bot", IsBot: true}, bot: &model.Bot{UserId: "bot", OwnerId: "translator"}},
		{name: "inactive", user: &model.User{Id: "bot", IsBot: true}, bot: &model.Bot{UserId: "bot", OwnerId: "translator", DeleteAt: 1}},
		{name: "foreign", user: &model.User{Id: "bot", IsBot: true}, bot: &model.Bot{UserId: "bot", OwnerId: "other"}, wantErr: true},
		{name: "human", user: &model.User{Id: "bot"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &translatorTestAPI{user: tc.user, bot: tc.bot}
			p := &Plugin{}
			p.SetAPI(api)
			err := p.OnActivate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("activate: %v", err)
			}
			if !tc.wantErr && (p.translatorBot.UserId != "bot" || api.bot.DeleteAt != 0) {
				t.Fatalf("bot not ready: %+v", api.bot)
			}
		})
	}
}

func TestTranslatorConfigurationValidation(t *testing.T) {
	api := &translatorTestAPI{config: configuration{
		TranslatorBot_OnOffBool:          true,
		TranslatorBot_Custom_ChannelList: []translatorChannel{{ChannelIDs: []string{"channel"}, Delivery: "reply"}},
	}}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	api.config.TranslatorBot_Custom_ChannelList[0].ChannelIDs[0] = "changed"
	if got := p.getConfiguration().TranslatorBot_Custom_ChannelList[0].ChannelIDs[0]; got != "channel" {
		t.Fatalf("configuration was mutated: %s", got)
	}
	api.config.TranslatorBot_Custom_ChannelList[0].Delivery = "invalid"
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("invalid configuration accepted")
	}
	if p.getConfiguration().TranslatorBot_Custom_ChannelList[0].Delivery != "reply" {
		t.Fatal("invalid configuration replaced active configuration")
	}
}

func TestMistralModelsConsoleAuthorization(t *testing.T) {
	p := &Plugin{}
	p.SetAPI(&translatorTestAPI{})
	for _, tc := range []struct {
		user, method string
		status       int
	}{
		{"", http.MethodGet, http.StatusUnauthorized},
		{"member", http.MethodGet, http.StatusForbidden},
		{"system-admin", http.MethodPost, http.StatusMethodNotAllowed},
		{"system-admin", http.MethodGet, http.StatusBadGateway},
	} {
		r := httptest.NewRequest(tc.method, "/mistral/models", nil)
		r.Header.Set("Mattermost-User-Id", tc.user)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("user %q: status=%d, body=%s", tc.user, w.Code, w.Body)
		}
	}
}
