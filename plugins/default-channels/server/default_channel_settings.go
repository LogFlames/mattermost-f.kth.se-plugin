package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

const defaultChannelSettingsKey = "default_channel_settings"

var errDefaultChannelSettingsPaused = errors.New("default channels are disabled")

type defaultChannelSettingsJob struct {
	TeamID    string
	ChannelID string
}

type defaultChannelSettingsState struct {
	Teams    []string
	Channels []string
	Pending  []defaultChannelSettingsJob
}

func (p *Plugin) queueDefaultChannelSettings(ctx context.Context, previous *configuration) error {
	lock, err := cluster.NewMutex(p.API, "default_channel_settings")
	if err != nil {
		return err
	}
	if err := lock.LockWithContext(ctx); err != nil {
		return err
	}
	defer lock.Unlock()
	_, _, err = p.syncDefaultChannelSettings(previous)
	return err
}

// Persist the snapshot and jobs together so failed writes can be retried.
func (p *Plugin) syncDefaultChannelSettings(previous *configuration) (*configuration, *defaultChannelSettingsState, error) {
	data, err := json.Marshal(p.API.GetPluginConfig())
	if err != nil {
		return nil, nil, err
	}
	var config configuration
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, nil, err
	}
	data, appErr := p.API.KVGet(defaultChannelSettingsKey)
	if appErr != nil {
		return nil, nil, appErr
	}
	var state defaultChannelSettingsState
	if len(data) > 0 {
		if err := json.Unmarshal(data, &state); err != nil {
			return nil, nil, err
		}
	}
	teams := slices.Clone(config.DefaultChannels_JoinLeaveFreeTeams)
	channels := config.defaultChannelIDs()
	slices.Sort(teams)
	slices.Sort(channels)
	teams = slices.Compact(teams)
	channels = slices.Compact(channels)
	if len(data) == 0 {
		// An existing configuration at first startup is a baseline, not an event.
		if previous == nil {
			state.Teams, state.Channels = teams, channels
			if err := p.saveDefaultChannelSettings(&state); err != nil {
				return nil, nil, err
			}
			return &config, &state, nil
		}
		state.Teams = slices.Clone(previous.DefaultChannels_JoinLeaveFreeTeams)
		state.Channels = previous.defaultChannelIDs()
	}
	if slices.Equal(teams, state.Teams) && slices.Equal(channels, state.Channels) {
		if len(data) == 0 {
			if err := p.saveDefaultChannelSettings(&state); err != nil {
				return nil, nil, err
			}
		}
		return &config, &state, nil
	}
	for _, teamID := range teams {
		newTeam := !slices.Contains(state.Teams, teamID)
		if newTeam {
			state.add(defaultChannelSettingsJob{TeamID: teamID})
		}
		for _, channelID := range channels {
			if newTeam || !slices.Contains(state.Channels, channelID) {
				state.add(defaultChannelSettingsJob{TeamID: teamID, ChannelID: channelID})
			}
		}
	}
	state.Teams, state.Channels = teams, channels
	state.Pending = slices.DeleteFunc(state.Pending, func(job defaultChannelSettingsJob) bool {
		return !slices.Contains(teams, job.TeamID) ||
			(job.ChannelID != "" && !slices.Contains(channels, job.ChannelID))
	})
	if err := p.saveDefaultChannelSettings(&state); err != nil {
		return nil, nil, err
	}
	return &config, &state, nil
}

func (state *defaultChannelSettingsState) add(job defaultChannelSettingsJob) {
	if !slices.Contains(state.Pending, job) {
		state.Pending = append(state.Pending, job)
	}
}

func (p *Plugin) saveDefaultChannelSettings(state *defaultChannelSettingsState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if appErr := p.API.KVSet(defaultChannelSettingsKey, data); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Plugin) runDefaultChannelSettings(ctx context.Context) {
	p.configurationLock.RLock()
	baseline := p.settingsBaseline
	p.configurationLock.RUnlock()
	if len(p.getConfiguration().DefaultChannels_JoinLeaveFreeTeams) == 0 && baseline == nil {
		return
	}
	lock, err := cluster.NewMutex(p.API, "default_channel_settings")
	if err != nil {
		p.reportError("Lock default channel settings failed", "error", err)
		return
	}
	if err := lock.LockWithContext(ctx); err != nil {
		if ctx.Err() == nil {
			p.reportError("Lock default channel settings failed", "error", err)
		}
		return
	}
	defer lock.Unlock()
	p.configurationLock.RLock()
	baseline = p.settingsBaseline
	p.configurationLock.RUnlock()
	config, state, err := p.syncDefaultChannelSettings(baseline)
	if err != nil {
		p.reportError("Queue default channel settings failed", "error", err)
		return
	}
	p.configurationLock.Lock()
	p.settingsBaseline = nil
	p.configurationLock.Unlock()
	if !config.DefaultChannels_OnOffBool {
		return
	}
	for _, job := range slices.Clone(state.Pending) {
		if ctx.Err() != nil || !p.getConfiguration().DefaultChannels_OnOffBool {
			return
		}
		if err := p.applyDefaultChannelSettings(job); err != nil {
			if errors.Is(err, errDefaultChannelSettingsPaused) {
				return
			}
			p.reportError("Default channel setting will retry", "team_id", job.TeamID, "channel_id", job.ChannelID, "error", err)
			continue
		}
		state.Pending = slices.DeleteFunc(state.Pending, func(pending defaultChannelSettingsJob) bool { return pending == job })
		if err := p.saveDefaultChannelSettings(state); err != nil {
			p.reportError("Save default channel settings progress failed", "team_id", job.TeamID, "channel_id", job.ChannelID, "error", err)
			return
		}
	}
}

func (p *Plugin) applyDefaultChannelSettings(job defaultChannelSettingsJob) error {
	current := p.getConfiguration()
	if !slices.Contains(current.DefaultChannels_JoinLeaveFreeTeams, job.TeamID) ||
		(job.ChannelID != "" && !slices.Contains(current.defaultChannelIDs(), job.ChannelID)) {
		return nil
	}
	var channel *model.Channel
	var appErr *model.AppError
	if job.ChannelID == "" {
		channel, appErr = p.API.GetChannelByName(job.TeamID, model.DefaultChannelName, false)
	} else {
		channel, appErr = p.API.GetChannel(job.ChannelID)
		if appErr != nil && appErr.StatusCode == http.StatusNotFound {
			return nil
		}
	}
	if appErr != nil {
		return appErr
	}
	if channel == nil {
		return errors.New("channel lookup returned no result")
	}
	if !eligibleDefaultChannel(channel, job.TeamID) || channel.DisableJoinLeaveMessages {
		return nil
	}
	current = p.getConfiguration()
	if !current.DefaultChannels_OnOffBool {
		return errDefaultChannelSettingsPaused
	}
	if !slices.Contains(current.DefaultChannels_JoinLeaveFreeTeams, job.TeamID) ||
		(job.ChannelID != "" && !slices.Contains(current.defaultChannelIDs(), job.ChannelID)) {
		return nil
	}
	updatedChannel := *channel
	updatedChannel.DisableJoinLeaveMessages = true
	updated, appErr := p.API.UpdateChannel(&updatedChannel)
	if appErr != nil {
		return appErr
	}
	if updated == nil || !updated.DisableJoinLeaveMessages {
		return fmt.Errorf("channel %s update did not confirm the native setting", channel.Id)
	}
	return nil
}

// hideJoinLeaveInNewTownSquare keeps join and leave messages hidden when a
// channel in a selected team becomes its Town Square. The returned channel
// replaces the pending update, so the setting commits with the rename.
func (p *Plugin) hideJoinLeaveInNewTownSquare(newChannel, oldChannel *model.Channel) *model.Channel {
	config := p.getConfiguration()
	if !config.DefaultChannels_OnOffBool || newChannel.DisableJoinLeaveMessages ||
		newChannel.Name != model.DefaultChannelName || oldChannel.Name == model.DefaultChannelName ||
		!slices.Contains(config.DefaultChannels_JoinLeaveFreeTeams, newChannel.TeamId) ||
		!eligibleDefaultChannel(newChannel, newChannel.TeamId) {
		return nil
	}
	updated := newChannel.DeepCopy()
	updated.DisableJoinLeaveMessages = true
	return updated
}
