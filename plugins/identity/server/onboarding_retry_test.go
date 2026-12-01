package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/teamchannels"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type onboardingRetryAPI struct {
	plugin.API
	kv          map[string][]byte
	settings    map[string]any
	members     map[string]bool
	unavailable bool
	adds        int
	placements  int
	onPlacement func()
	channels    []*model.Channel
	defaultIDs  []string
	enabled     bool
	muted       []string
}

func (a *onboardingRetryAPI) LogError(string, ...any)         {}
func (a *onboardingRetryAPI) GetPluginConfig() map[string]any { return a.settings }
func (a *onboardingRetryAPI) SavePluginConfig(settings map[string]any) *model.AppError {
	a.settings = settings
	return nil
}
func (a *onboardingRetryAPI) KVGet(key string) ([]byte, *model.AppError) {
	return bytes.Clone(a.kv[key]), nil
}
func (a *onboardingRetryAPI) KVSet(key string, value []byte) *model.AppError {
	a.kv[key] = bytes.Clone(value)
	return nil
}
func (a *onboardingRetryAPI) KVSetWithOptions(key string, value []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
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
func (a *onboardingRetryAPI) KVDelete(key string) *model.AppError {
	delete(a.kv, key)
	return nil
}
func (a *onboardingRetryAPI) KVList(page, perPage int) ([]string, *model.AppError) {
	keys := make([]string, 0, len(a.kv))
	for key := range a.kv {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys[min(page*perPage, len(keys)):min((page+1)*perPage, len(keys))], nil
}
func (a *onboardingRetryAPI) GetChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	if !a.members[channelID+":"+userID] {
		return nil, testAppError(http.StatusNotFound)
	}
	return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
}
func (a *onboardingRetryAPI) AddChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	a.adds++
	a.members[channelID+":"+userID] = true
	return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
}
func (a *onboardingRetryAPI) GetTeamMember(teamID, userID string) (*model.TeamMember, *model.AppError) {
	return &model.TeamMember{TeamId: teamID, UserId: userID}, nil
}
func (a *onboardingRetryAPI) GetUser(userID string) (*model.User, *model.AppError) {
	return &model.User{Id: userID}, nil
}
func (a *onboardingRetryAPI) GetTeam(teamID string) (*model.Team, *model.AppError) {
	return &model.Team{Id: teamID, Name: teamID}, nil
}
func (a *onboardingRetryAPI) GetPublicChannelsForTeam(teamID string, page, perPage int) ([]*model.Channel, *model.AppError) {
	var channels []*model.Channel
	for _, channel := range a.channels {
		if channel.TeamId == teamID && channel.Type == model.ChannelTypeOpen {
			channels = append(channels, channel)
		}
	}
	return channels[min(page*perPage, len(channels)):min((page+1)*perPage, len(channels))], nil
}
func (a *onboardingRetryAPI) UpdateChannelMemberNotifications(channelID, userID string, props map[string]string) (*model.ChannelMember, *model.AppError) {
	a.muted = append(a.muted, channelID)
	return &model.ChannelMember{ChannelId: channelID, UserId: userID, NotifyProps: props}, nil
}
func (a *onboardingRetryAPI) PluginHTTP(request *http.Request) *http.Response {
	if a.unavailable {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("disabled"))}
	}
	ids := a.defaultIDs
	if ids == nil {
		ids = []string{}
	}
	data, _ := json.Marshal(teamchannels.DefaultChannels{Version: teamchannels.Version, ChannelIDs: ids, Enabled: a.enabled})
	body := string(data)
	if strings.HasSuffix(request.URL.Path, teamchannels.Placement) {
		a.placements++
		if a.onPlacement != nil {
			a.onPlacement()
			a.onPlacement = nil
		}
		body = `{"version":1}`
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestOnboardingRetriesSurviveUnavailableDependencyAndRestart(t *testing.T) {
	userID, channelID := model.NewId(), model.NewId()
	api := &onboardingRetryAPI{kv: map[string][]byte{}, settings: map[string]any{}, members: map[string]bool{}, unavailable: true}
	p := &Plugin{}
	p.SetAPI(api)
	p.setConfiguration(&configuration{Enabled: true, KeycloakEnabled: true, MigrationEnabled: true, InternationalStudents_OnOffBool: true, InternationalStudents_DefaultChannels: []string{channelID}})
	if err := p.queueOnboardingRetry(userID); err != nil {
		t.Fatal(err)
	}
	p.runOnboardingRetries(context.Background())
	if len(api.kv) != 1 || api.adds != 1 {
		t.Fatalf("dependency failure lost work or membership: jobs=%d adds=%d", len(api.kv), api.adds)
	}
	api.unavailable = false
	restarted := &Plugin{}
	restarted.SetAPI(api)
	restarted.setConfiguration(p.getConfiguration().Clone())
	restarted.runOnboardingRetries(context.Background())
	if len(api.kv) != 0 || api.adds != 1 || api.placements != 1 {
		t.Fatalf("retry was not idempotent: jobs=%d adds=%d placements=%d", len(api.kv), api.adds, api.placements)
	}
}

func TestOnboardingRetryDoesNotDeleteNewerWork(t *testing.T) {
	userID, channelID := model.NewId(), model.NewId()
	api := &onboardingRetryAPI{kv: map[string][]byte{}, settings: map[string]any{}, members: map[string]bool{}}
	p := &Plugin{}
	p.SetAPI(api)
	p.setConfiguration(&configuration{Enabled: true, KeycloakEnabled: true, MigrationEnabled: true, InternationalStudents_OnOffBool: true, InternationalStudents_DefaultChannels: []string{channelID}})
	if err := p.queueOnboardingRetry(userID); err != nil {
		t.Fatal(err)
	}
	api.onPlacement = func() {
		if err := p.queueOnboardingRetry(userID); err != nil {
			t.Fatal(err)
		}
	}
	p.runOnboardingRetries(context.Background())
	if len(api.kv) != 1 {
		t.Fatal("a concurrent retry request was deleted")
	}
	p.runOnboardingRetries(context.Background())
	if len(api.kv) != 0 || api.adds != 1 {
		t.Fatalf("new work was not retried idempotently: jobs=%d adds=%d", len(api.kv), api.adds)
	}
}

func TestOnboardingRetryPausesMidJobAndResumes(t *testing.T) {
	userID, first, second := model.NewId(), model.NewId(), model.NewId()
	api := &onboardingRetryAPI{kv: map[string][]byte{}, settings: map[string]any{}, members: map[string]bool{}}
	p := &Plugin{}
	p.SetAPI(api)
	config := &configuration{Enabled: true, InternationalStudents_OnOffBool: true, InternationalStudents_DefaultChannels: []string{first, second}}
	p.setConfiguration(config)
	if err := p.queueOnboardingRetry(userID); err != nil {
		t.Fatal(err)
	}
	api.onPlacement = func() { p.setConfiguration(&configuration{}) }
	p.runOnboardingRetries(context.Background())
	if len(api.kv) != 1 || api.adds != 1 || api.members[second+":"+userID] {
		t.Fatalf("disabled retry continued or lost work: jobs=%d adds=%d", len(api.kv), api.adds)
	}
	p.setConfiguration(config.Clone())
	p.runOnboardingRetries(context.Background())
	if len(api.kv) != 0 || api.adds != 2 || !api.members[second+":"+userID] {
		t.Fatalf("retry did not resume: jobs=%d adds=%d", len(api.kv), api.adds)
	}
}

func TestReviewedRetryOnlyAddsReviewedChannel(t *testing.T) {
	userID, teamID, channelID, unrelatedID := model.NewId(), model.NewId(), model.NewId(), model.NewId()
	api := &onboardingRetryAPI{kv: map[string][]byte{}, settings: map[string]any{}, members: map[string]bool{}}
	p := &Plugin{}
	p.SetAPI(api)
	p.setConfiguration(&configuration{Enabled: true, KeycloakEnabled: true, MigrationEnabled: true, InternationalStudents_OnOffBool: true, InternationalStudents_DefaultChannels: []string{channelID, unrelatedID}})
	if err := p.queueReviewedChannelRetry(userID, teamID, channelID); err != nil {
		t.Fatal(err)
	}
	p.runOnboardingRetries(context.Background())
	if len(api.kv) != 0 || !api.members[channelID+":"+userID] || api.members[unrelatedID+":"+userID] || api.adds != 1 {
		t.Fatalf("reviewed retry exceeded its scope: jobs=%d members=%v", len(api.kv), api.members)
	}
}

func TestMutingWaitsForAsynchronousDefaultMembership(t *testing.T) {
	userID, teamID, townID, customID, englishID := model.NewId(), model.NewId(), model.NewId(), model.NewId(), model.NewId()
	api := &onboardingRetryAPI{
		kv: map[string][]byte{}, settings: map[string]any{},
		members: map[string]bool{townID + ":" + userID: true},
		enabled: true, defaultIDs: []string{customID, englishID},
		channels: []*model.Channel{
			{Id: townID, TeamId: teamID, Name: model.DefaultChannelName, Type: model.ChannelTypeOpen},
			{Id: customID, TeamId: teamID, Name: "default", Type: model.ChannelTypeOpen},
			{Id: englishID, TeamId: teamID, Name: "english", Type: model.ChannelTypeOpen},
		},
	}
	p := &Plugin{}
	p.SetAPI(api)
	p.setConfiguration(&configuration{Enabled: true, KeycloakEnabled: true, MigrationEnabled: true, InternationalStudents_OnOffBool: true, InternationalStudents_DefaultSwedishTeams: []string{teamID}, InternationalStudents_EnglishChannels: []string{englishID}})
	if err := p.muteExistingDefaultChannels(userID); err == nil {
		t.Fatal("missing scheduled default membership must remain retryable")
	}
	api.members[customID+":"+userID] = true
	if err := p.muteExistingDefaultChannels(userID); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(api.muted, townID) || !slices.Contains(api.muted, customID) || slices.Contains(api.muted, englishID) {
		t.Fatalf("incorrect mute targets: %v", api.muted)
	}
}
