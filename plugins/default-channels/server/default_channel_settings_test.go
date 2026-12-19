package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

type defaultChannelSettingsTestAPI struct {
	*defaultChannelTestAPI
	updated []string
	fail    string
}

func (a *defaultChannelSettingsTestAPI) UpdateChannel(channel *model.Channel) (*model.Channel, *model.AppError) {
	if channel.Id == a.fail {
		return nil, testAppError(http.StatusServiceUnavailable)
	}
	a.updated = append(a.updated, channel.Id)
	if channel.Id == a.channel.Id {
		a.channel = *channel
	} else {
		a.channels[channel.Id] = *channel
	}
	return channel, nil
}

func newDefaultChannelSettingsTestPlugin(t *testing.T) (*Plugin, *defaultChannelSettingsTestAPI) {
	t.Helper()
	p, base := newDefaultChannelTestPlugin(t)
	api := &defaultChannelSettingsTestAPI{defaultChannelTestAPI: base}
	p.SetAPI(api)
	api.channels["town"] = model.Channel{Id: "town", TeamId: "team", Name: model.DefaultChannelName, Type: model.ChannelTypeOpen}
	api.channels["other"] = model.Channel{Id: "other", TeamId: "other-team", Name: "other", Type: model.ChannelTypeOpen}
	return p, api
}

func updateDefaultChannelSettings(t *testing.T, p *Plugin, api *defaultChannelSettingsTestAPI, teams, channels []string) {
	t.Helper()
	api.settings["defaultchannels_joinleavefreeteams"] = teams
	api.settings["defaultchannels_custom"] = channels
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultChannelSettingsRespondOnlyToSelectionEvents(t *testing.T) {
	p, api := newDefaultChannelSettingsTestPlugin(t)
	updateDefaultChannelSettings(t, p, api, nil, []string{"channel", "other"})
	updateDefaultChannelSettings(t, p, api, []string{"team"}, []string{"channel", "other"})
	p.runDefaultChannelSettings(context.Background())
	slices.Sort(api.updated)
	if !slices.Equal(api.updated, []string{"channel", "town"}) || api.channels["other"].DisableJoinLeaveMessages {
		t.Fatalf("unexpected updated channels: %v", api.updated)
	}

	// A later manual change is not undone by restarts, unrelated settings, or
	// the addition of another default channel.
	api.channel.DisableJoinLeaveMessages = false
	api.updated = nil
	api.channels["new"] = model.Channel{Id: "new", TeamId: "team", Name: "new", Type: model.ChannelTypePrivate}
	updateDefaultChannelSettings(t, p, api, []string{"team"}, []string{"channel", "other", "new"})
	p.runDefaultChannelSettings(context.Background())
	if !slices.Equal(api.updated, []string{"new"}) || api.channel.DisableJoinLeaveMessages {
		t.Fatalf("unrelated defaults were updated: %v", api.updated)
	}
	api.updated = nil
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	p.runDefaultChannelSettings(context.Background())
	if len(api.updated) != 0 {
		t.Fatalf("unchanged configuration reapplied settings: %v", api.updated)
	}

	updateDefaultChannelSettings(t, p, api, nil, []string{"channel", "new"})
	if !api.channels["town"].DisableJoinLeaveMessages || !api.channels["new"].DisableJoinLeaveMessages {
		t.Fatal("removing a team reset the native setting")
	}
	updateDefaultChannelSettings(t, p, api, []string{"team"}, []string{"channel", "new"})
	p.runDefaultChannelSettings(context.Background())
	if !api.channel.DisableJoinLeaveMessages {
		t.Fatal("reselecting the team did not apply the native setting")
	}
}

func TestDefaultChannelSettingsRetryAfterRestartAndPause(t *testing.T) {
	p, api := newDefaultChannelSettingsTestPlugin(t)
	api.fail = "channel"
	updateDefaultChannelSettings(t, p, api, []string{"team"}, []string{"channel"})
	p.runDefaultChannelSettings(context.Background())
	var state defaultChannelSettingsState
	if err := json.Unmarshal(api.kv[defaultChannelSettingsKey], &state); err != nil || len(state.Pending) != 1 || state.Pending[0].ChannelID != "channel" {
		t.Fatalf("failed update not persisted: %+v, %v", state, err)
	}
	api.settings["defaultchannels_onoffbool"] = false
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	api.fail = ""
	p.runDefaultChannelSettings(context.Background())
	if api.channel.DisableJoinLeaveMessages {
		t.Fatal("disabled feature executed pending work")
	}
	restarted := &Plugin{pluginBot: model.Bot{UserId: "bot"}}
	restarted.SetAPI(api)
	api.p = restarted
	api.settings["defaultchannels_onoffbool"] = true
	if err := restarted.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	restarted.runDefaultChannelSettings(context.Background())
	if !api.channel.DisableJoinLeaveMessages {
		t.Fatal("pending update was not retried after restart")
	}
}

func TestDefaultChannelSettingsCancelRemovedSelections(t *testing.T) {
	p, api := newDefaultChannelSettingsTestPlugin(t)
	api.fail = "channel"
	updateDefaultChannelSettings(t, p, api, []string{"team"}, []string{"channel"})
	p.runDefaultChannelSettings(context.Background())
	updateDefaultChannelSettings(t, p, api, []string{"team"}, nil)
	api.fail = ""
	p.runDefaultChannelSettings(context.Background())
	if api.channel.DisableJoinLeaveMessages {
		t.Fatal("removed default channel was updated")
	}
}

func TestDefaultChannelSettingsRetriesFailedInitialQueue(t *testing.T) {
	p, api := newDefaultChannelSettingsTestPlugin(t)
	api.settings["defaultchannels_joinleavefreeteams"] = []string{"team"}
	api.settings["defaultchannels_custom"] = []string{"channel"}
	api.failSave = true
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("queue failure was not reported")
	}

	api.failSave = false
	p.runDefaultChannelSettings(context.Background())
	if !api.channel.DisableJoinLeaveMessages || !api.channels["town"].DisableJoinLeaveMessages {
		t.Fatal("failed selection was not queued on retry")
	}
}

func TestDefaultChannelSettingsInitialConfigurationIsNotAnEvent(t *testing.T) {
	_, api := newDefaultChannelSettingsTestPlugin(t)
	api.settings["defaultchannels_joinleavefreeteams"] = []string{"team"}
	api.settings["defaultchannels_custom"] = []string{"channel"}
	restarted := &Plugin{pluginBot: model.Bot{UserId: "bot"}}
	restarted.SetAPI(api)
	api.p = restarted
	if err := restarted.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	restarted.runDefaultChannelSettings(context.Background())
	if len(api.updated) != 0 {
		t.Fatalf("initial configuration changed channels: %v", api.updated)
	}
}
