package main

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/bot-settings/server/websitepublisher"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type testAPI struct {
	plugin.API
	config       configuration
	active       bool
	groupMembers []*model.User
	groupErr     *model.AppError
	logs         int
	loadErr      error
}

func (a *testAPI) LoadPluginConfiguration(target any) error {
	if a.loadErr != nil {
		return a.loadErr
	}
	data, err := json.Marshal(a.config)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}
func (a *testAPI) GetUser(id string) (*model.User, *model.AppError) {
	user := &model.User{Id: id, IsBot: true}
	if !a.active {
		user.DeleteAt = 1
	}
	return user, nil
}
func (a *testAPI) GetBot(id string, _ bool) (*model.Bot, *model.AppError) {
	return &model.Bot{UserId: id}, nil
}
func (a *testAPI) GetGroup(id string) (*model.Group, *model.AppError) {
	return &model.Group{Id: id}, a.groupErr
}
func (a *testAPI) GetGroupMemberUsers(string, int, int) ([]*model.User, *model.AppError) {
	return a.groupMembers, a.groupErr
}
func (a *testAPI) LogError(string, ...any) { a.logs++ }

func TestPluginFreshInstallConfigurationUpdatesAndLivePermissions(t *testing.T) {
	api := &testAPI{active: true}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	if err := p.OnActivate(); err != nil {
		t.Fatal(err)
	}
	bot, group, first, second := model.NewId(), model.NewId(), model.NewId(), model.NewId()
	api.config = configuration{
		WebsitePublisherBotID:        bot,
		WebsitePublisherChannels:     []websitepublisher.Channel{{ChannelID: model.NewId(), Language: "en"}},
		WebsitePublisherGlobalGroups: []string{group},
	}
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	fetch := func(caller string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("GET", "/bots/website-publisher/settings", nil)
		request.Header.Set("Mattermost-User-ID", caller)
		writer := httptest.NewRecorder()
		p.ServeHTTP(nil, writer, request)
		return writer
	}
	for _, member := range []string{first, second} {
		api.groupMembers = []*model.User{{Id: member}}
		writer := fetch(bot)
		if writer.Code != 200 {
			t.Fatalf("status %d: %s", writer.Code, writer.Body)
		}
		var response websitepublisher.Response
		if err := json.Unmarshal(writer.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if len(response.GlobalPermissions.ResolvedUsers) != 1 || response.GlobalPermissions.ResolvedUsers[0] != member ||
			len(response.Channels) != 1 || response.Channels[0].Language != "en" {
			t.Fatalf("incorrect live settings: %+v", response)
		}
	}
	api.config.WebsitePublisherChannels[0].Language = "invalid"
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("accepted invalid update")
	}
	if writer := fetch(bot); writer.Code != 503 || strings.Contains(writer.Body.String(), `"channels"`) || strings.Contains(writer.Body.String(), "invalid") {
		t.Fatalf("invalid update must not expose stale settings or diagnostics: %d %s", writer.Code, writer.Body)
	}
	api.config.WebsitePublisherChannels[0].Language = "en"
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	if writer := fetch(bot); writer.Code != 200 || !strings.Contains(writer.Body.String(), `"language":"en"`) {
		t.Fatalf("corrected update did not restore settings: %d %s", writer.Code, writer.Body)
	}
	if writer := fetch(model.NewId()); writer.Code != 403 {
		t.Fatal("other user read settings")
	}
	api.groupErr = &model.AppError{StatusCode: 404}
	if writer := fetch(bot); writer.Code != 500 || strings.Contains(writer.Body.String(), `"channels"`) || api.logs == 0 {
		t.Fatalf("group failure not safely reported: %s", writer.Body)
	}
	api.groupErr = nil
	api.active = false
	if writer := fetch(bot); writer.Code != 503 {
		t.Fatal("inactive bot read settings")
	}
}

func TestInvalidStartupConfigurationAllowsActivationAndRecovery(t *testing.T) {
	bot := model.NewId()
	api := &testAPI{
		active: true,
		config: configuration{
			WebsitePublisherBotID: bot,
			WebsitePublisherCommittees: []websitepublisher.Committee{{
				Key: "committee", Emoji: ":invalid:",
			}},
		},
	}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err == nil || !strings.Contains(err.Error(), "committee entry 1") {
		t.Fatalf("expected actionable invalid-configuration error, got %v", err)
	}
	if err := p.OnActivate(); err != nil {
		t.Fatalf("invalid configuration prevented plugin activation: %v", err)
	}
	fetch := func(user string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("GET", "/bots/website-publisher/settings", nil)
		request.Header.Set("Mattermost-User-ID", user)
		writer := httptest.NewRecorder()
		p.ServeHTTP(nil, writer, request)
		return writer
	}
	if writer := fetch(bot); writer.Code != 503 || strings.Contains(writer.Body.String(), ":invalid:") || strings.Contains(writer.Body.String(), `"committees"`) {
		t.Fatalf("invalid startup configuration must fail closed: %d %s", writer.Code, writer.Body)
	}
	if api.logs == 0 {
		t.Fatal("invalid configuration was not reported")
	}
	if writer := fetch(""); writer.Code != 401 {
		t.Fatalf("anonymous request got %d", writer.Code)
	}
	api.config.WebsitePublisherCommittees = nil
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	if writer := fetch(bot); writer.Code != 200 {
		t.Fatalf("valid configuration did not restore endpoint: %d %s", writer.Code, writer.Body)
	}
	if writer := fetch(model.NewId()); writer.Code != 403 {
		t.Fatalf("unexpected access after recovery: %d", writer.Code)
	}
	api.loadErr = errors.New("configuration load failed")
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("expected configuration load failure")
	}
	if writer := fetch(bot); writer.Code != 503 || strings.Contains(writer.Body.String(), `"committees"`) {
		t.Fatalf("failed configuration load must not serve stale settings: %d %s", writer.Code, writer.Body)
	}
	api.loadErr = nil
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	if writer := fetch(bot); writer.Code != 200 {
		t.Fatalf("endpoint did not recover after load failure: %d %s", writer.Code, writer.Body)
	}
}

func TestPluginRejectsNonBotAndAllowsUnsetBot(t *testing.T) {
	api := &testAPI{config: configuration{WebsitePublisherBotID: model.NewId()}, active: false}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("accepted inactive account")
	}
	api.config.WebsitePublisherBotID = ""
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", "/bots/website-publisher/settings", nil)
	request.Header.Set("Mattermost-User-ID", model.NewId())
	writer := httptest.NewRecorder()
	p.ServeHTTP(nil, writer, request)
	if writer.Code != 503 || api.logs == 0 {
		t.Fatalf("unset bot status %d, logs %d", writer.Code, api.logs)
	}
}

type statusTestAPI struct {
	testAPI
	admin bool
}

func (a *statusTestAPI) HasPermissionTo(string, *model.Permission) bool { return a.admin }

func TestDashboardStatusIsAdminOnlyAndReportsInvalidConfiguration(t *testing.T) {
	api := &statusTestAPI{testAPI: testAPI{config: configuration{ErrorChannelID: "not-an-id"}}}
	p := &Plugin{}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("invalid configuration accepted")
	}
	if _, configErr := p.snapshot(); configErr == nil {
		t.Fatal("settings endpoint was not marked unavailable")
	}
	request := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/admin/status", nil)
		r.Header.Set("Mattermost-User-Id", "user")
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		return w
	}
	if code := request().Code; code != 403 {
		t.Fatalf("non-admin status = %d", code)
	}
	api.admin = true
	var body struct {
		Items []struct{ Label, Level string } `json:"items"`
	}
	if err := json.NewDecoder(request().Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) == 0 || body.Items[0].Label != "Configuration" || body.Items[0].Level != "error" {
		t.Fatalf("status = %+v", body.Items)
	}
}
