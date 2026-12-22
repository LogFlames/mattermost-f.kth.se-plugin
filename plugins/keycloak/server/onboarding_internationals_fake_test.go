package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	testEnglishTeam      = "englishteamid00000000000000"
	testSwedishTeam      = "swedishteamid00000000000000"
	testIntlChannel      = "intlchannelid00000000000000"
	testTownSquare       = "townsquareid000000000000000"
	testSwedishDefault   = "swedishdefaultid00000000000"
	testEnglishAllowlist = "englishallowid0000000000000"
	testStudentEmail     = "student@example.org"
)

// internationalTestAPI simulates the Mattermost state touched by onboarding.
type internationalTestAPI struct {
	*adminTestAPI
	mu             sync.Mutex
	plugin         *Plugin
	kv             map[string][]byte
	settings       map[string]any
	teams          map[string]*model.Team
	teamMembers    map[string]bool
	channels       map[string]*model.Channel
	channelMembers map[string]*model.ChannelMember
	defaults       []string
	placements     int
	mutations      int
	failMute       bool
	commands       map[string]bool
}

func newInternationalTestPlugin(t *testing.T, settings map[string]any) (*Plugin, *internationalTestAPI) {
	t.Helper()
	p, base := newAdminTestPlugin(t)
	base.users = append(base.users,
		&model.User{Id: "student", Username: "student", Email: testStudentEmail, AuthService: model.UserAuthServiceSaml},
		&model.User{Id: "local", Username: "local", Email: "local@example.org"},
	)
	api := &internationalTestAPI{
		adminTestAPI: base, plugin: p, kv: map[string][]byte{}, settings: map[string]any{
			"auditchannelid": "audit", "auditlevel": "all", "errorchannelid": "errors",
			"keycloakclientid": "client", "keycloakclientsecret": "secret",
			"internationalstudents_onoffbool":               true,
			"internationalstudents_forcesynccommandenabled": true,
			"internationalstudents_defaultenglishteams":     []any{testEnglishTeam},
			"internationalstudents_defaultswedishteams":     []any{testSwedishTeam},
			"internationalstudents_defaultchannels":         []any{testIntlChannel},
			"internationalstudents_englishchannels":         []any{testEnglishAllowlist},
		},
		teams: map[string]*model.Team{
			testEnglishTeam: {Id: testEnglishTeam, Name: "english", DisplayName: "English"},
			testSwedishTeam: {Id: testSwedishTeam, Name: "swedish", DisplayName: "Swedish"},
		},
		teamMembers: map[string]bool{},
		channels: map[string]*model.Channel{
			testIntlChannel:      {Id: testIntlChannel, TeamId: testEnglishTeam, Name: "international", DisplayName: "International", Type: model.ChannelTypeOpen},
			testTownSquare:       {Id: testTownSquare, TeamId: testSwedishTeam, Name: model.DefaultChannelName, DisplayName: "Town Square", Type: model.ChannelTypeOpen},
			testSwedishDefault:   {Id: testSwedishDefault, TeamId: testSwedishTeam, Name: "allmant", DisplayName: "Allmänt", Type: model.ChannelTypeOpen},
			testEnglishAllowlist: {Id: testEnglishAllowlist, TeamId: testSwedishTeam, Name: "english", DisplayName: "English", Type: model.ChannelTypeOpen},
		},
		channelMembers: map[string]*model.ChannelMember{},
		defaults:       []string{testSwedishDefault, testEnglishAllowlist},
		commands:       map[string]bool{},
	}
	for key, value := range settings {
		api.settings[key] = value
	}
	p.SetAPI(api)
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	return p, api
}

func (a *internationalTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return bytes.Clone(a.kv[key]), nil
}
func (a *internationalTestAPI) KVSetWithExpiry(key string, value []byte, _ int64) *model.AppError {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.kv[key] = bytes.Clone(value)
	return nil
}
func (a *internationalTestAPI) KVSetWithOptions(key string, value []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()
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
func (a *internationalTestAPI) LogInfo(string, ...any)  {}
func (a *internationalTestAPI) LogDebug(string, ...any) {}
func (a *internationalTestAPI) LoadPluginConfiguration(dest any) error {
	data, err := json.Marshal(a.settings)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dest)
}
func (a *internationalTestAPI) GetPluginConfig() map[string]any { return a.settings }
func (a *internationalTestAPI) SavePluginConfig(settings map[string]any) *model.AppError {
	a.mutations++
	a.settings = settings
	if err := a.plugin.OnConfigurationChange(); err != nil {
		return testAppError(http.StatusInternalServerError)
	}
	return nil
}
func (a *internationalTestAPI) RegisterCommand(command *model.Command) error {
	a.commands[command.Trigger] = true
	return nil
}
func (a *internationalTestAPI) UnregisterCommand(_, trigger string) error {
	delete(a.commands, trigger)
	return nil
}
func (a *internationalTestAPI) GetTeam(teamID string) (*model.Team, *model.AppError) {
	if team, ok := a.teams[teamID]; ok {
		return team, nil
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *internationalTestAPI) GetTeamMember(teamID, userID string) (*model.TeamMember, *model.AppError) {
	if a.teamMembers[teamID+"/"+userID] {
		return &model.TeamMember{TeamId: teamID, UserId: userID}, nil
	}
	return nil, testAppError(http.StatusNotFound)
}

// CreateTeamMember mimics Mattermost and the default channels plugin by adding
// the user to the team's default channels.
func (a *internationalTestAPI) CreateTeamMember(teamID, userID string) (*model.TeamMember, *model.AppError) {
	a.mutations++
	a.teamMembers[teamID+"/"+userID] = true
	for _, channel := range a.channels {
		if channel.TeamId == teamID && (channel.Name == model.DefaultChannelName || slices.Contains(a.defaults, channel.Id)) {
			a.channelMembers[channel.Id+"/"+userID] = &model.ChannelMember{ChannelId: channel.Id, UserId: userID, NotifyProps: model.GetDefaultChannelNotifyProps()}
		}
	}
	return &model.TeamMember{TeamId: teamID, UserId: userID}, nil
}
func (a *internationalTestAPI) GetChannel(id string) (*model.Channel, *model.AppError) {
	if channel, ok := a.channels[id]; ok {
		return channel, nil
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *internationalTestAPI) GetPublicChannelsForTeam(teamID string, page, _ int) ([]*model.Channel, *model.AppError) {
	channels := []*model.Channel{}
	if page > 0 {
		return channels, nil
	}
	for _, id := range []string{testIntlChannel, testTownSquare, testSwedishDefault, testEnglishAllowlist} {
		if a.channels[id].TeamId == teamID {
			channels = append(channels, a.channels[id])
		}
	}
	return channels, nil
}
func (a *internationalTestAPI) GetChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	if member, ok := a.channelMembers[channelID+"/"+userID]; ok {
		return member, nil
	}
	return nil, testAppError(http.StatusNotFound)
}
func (a *internationalTestAPI) AddChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	a.mutations++
	member := &model.ChannelMember{ChannelId: channelID, UserId: userID, NotifyProps: model.GetDefaultChannelNotifyProps()}
	a.channelMembers[channelID+"/"+userID] = member
	return member, nil
}
func (a *internationalTestAPI) UpdateChannelMemberNotifications(channelID, userID string, props map[string]string) (*model.ChannelMember, *model.AppError) {
	if a.failMute {
		return nil, testAppError(http.StatusInternalServerError)
	}
	a.mutations++
	member := a.channelMembers[channelID+"/"+userID]
	member.NotifyProps = props
	return member, nil
}
func (a *internationalTestAPI) PluginHTTP(request *http.Request) *http.Response {
	body := `{"version":1}`
	switch {
	case strings.HasSuffix(request.URL.Path, "/category-placement"):
		a.placements++
	case strings.HasSuffix(request.URL.Path, "/default-channels"):
		data, _ := json.Marshal(map[string]any{"version": 1, "channel_ids": a.defaults, "enabled": true})
		body = string(data)
	default:
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func (a *internationalTestAPI) user(id string) *model.User {
	user, _ := a.GetUser(id)
	return user
}

func (a *internationalTestAPI) muted(channelID string) bool {
	member, ok := a.channelMembers[channelID+"/student"]
	return ok && member.IsChannelMuted()
}

func (a *internationalTestAPI) posts(channelID string) []string {
	messages := []string{}
	for _, post := range a.auditPosts {
		if post.ChannelId == channelID {
			messages = append(messages, post.Message)
		}
	}
	return messages
}

func (a *internationalTestAPI) assertOnboarded(t *testing.T) {
	t.Helper()
	if !a.teamMembers[testEnglishTeam+"/student"] || !a.teamMembers[testSwedishTeam+"/student"] {
		t.Fatal("student was not added to both onboarding teams")
	}
	if a.channelMembers[testIntlChannel+"/student"] == nil {
		t.Fatal("student was not added to the international channel")
	}
	if !slices.Contains(a.plugin.getConfiguration().InternationalStudents_Users, "student") {
		t.Fatal("student was not tracked")
	}
	if !a.muted(testTownSquare) || !a.muted(testSwedishDefault) || a.muted(testEnglishAllowlist) || a.muted(testIntlChannel) {
		t.Fatal("Swedish default channels were not muted correctly")
	}
}

// keycloakInternationalServer answers Keycloak lookups; a nonzero status fails them.
func keycloakInternationalServer(t *testing.T, international *bool, status *int) *int {
	t.Helper()
	lookups := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			_, _ = w.Write([]byte(`{"access_token":"test"}`))
			return
		}
		lookups++
		if *status != 0 {
			w.WriteHeader(*status)
			return
		}
		if r.URL.Query().Get("email") != testStudentEmail {
			t.Errorf("unexpected Keycloak lookup: %s", r.URL)
		}
		value := "No"
		if *international {
			value = "Yes"
		}
		_, _ = w.Write([]byte(`[{"attributes":{"isActuallyInternational":["` + value + `"]}}]`))
	}))
	t.Cleanup(server.Close)
	oldURL := keycloakURL
	keycloakURL = server.URL
	t.Cleanup(func() { keycloakURL = oldURL })
	return &lookups
}

func runForceSync(p *Plugin, actor, arguments string) string {
	response, _ := p.ExecuteCommand(nil, &model.CommandArgs{UserId: actor, Command: "/force_sync_internationals " + arguments})
	return response.Text
}

func dashboardCall(t *testing.T, p *Plugin, actor, endpoint string, body any) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/admin/"+endpoint, bytes.NewReader(data))
	r.Header.Set("Mattermost-User-Id", actor)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	return w
}
