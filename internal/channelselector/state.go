package channelselector

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	pageSize = 200
)

type channelState struct {
	Admin   bool            `json:"admin"`
	Members map[string]bool `json:"members"`
	Pending map[string]bool `json:"pending"`
}

func (p *Feature) loadState(channelID string) (*channelState, error) {
	data, err := p.api.KVGet(p.definition.ChannelPrefix + channelID)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}
	var state channelState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("decode channel state: %w", err)
	}
	if state.Members == nil || state.Pending == nil {
		return nil, errors.New("incomplete channel state")
	}
	return &state, nil
}

func (p *Feature) saveState(channelID string, state *channelState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if appErr := p.api.KVSet(p.definition.ChannelPrefix+channelID, data); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Feature) channelMembers(channelID string) (map[string]bool, *model.ChannelMember, error) {
	members := make(map[string]bool)
	var botMember *model.ChannelMember
	for page := 0; ; page++ {
		batch, err := p.api.GetChannelMembers(channelID, page, pageSize)
		if err != nil {
			return nil, nil, err
		}
		for i := range batch {
			member := &batch[i]
			members[member.UserId] = true
			if member.UserId == p.botID {
				botMember = member
			}
		}
		if len(batch) < pageSize {
			break
		}
	}
	delete(members, p.botID)
	return members, botMember, nil
}

func (p *Feature) reconcileChannel(channel *model.Channel, baseline bool) error {
	return p.reconcileChannelWithInitialRole(channel, baseline, nil)
}

func (p *Feature) reconcileChannelWithInitialRole(channel *model.Channel, baseline bool, initialRole *bool) error {
	if !p.getConfiguration().Enabled {
		return nil
	}
	if channel.Name == model.DefaultChannelName && !p.getConfiguration().IncludeTownSquare {
		return nil
	}
	members, botMember, err := p.channelMembers(channel.Id)
	if err != nil {
		return err
	}
	// Membership hooks also cover channels without this feature's selector bot.
	if botMember == nil {
		return nil
	}
	admin := botMember.SchemeAdmin
	state, err := p.loadState(channel.Id)
	if err != nil {
		return err
	}
	firstBackfill := baseline && state == nil && initialRole != nil
	if baseline && state == nil {
		initialAdmin := admin
		if initialRole != nil {
			initialAdmin = *initialRole
		}
		state = &channelState{Admin: initialAdmin, Members: members, Pending: make(map[string]bool)}
		if initialRole == nil {
			return p.saveState(channel.Id, state)
		}
	}
	if state == nil {
		state = &channelState{Members: make(map[string]bool), Pending: make(map[string]bool)}
	}
	roleChanged := state.Admin != admin
	if roleChanged {
		for id := range members {
			state.Pending[id] = admin
		}
	} else if firstBackfill && admin {
		for id := range members {
			state.Pending[id] = true
		}
	} else if admin {
		for id := range members {
			if !state.Members[id] {
				state.Pending[id] = true
			}
		}
	}
	for id := range state.Pending {
		if !members[id] {
			delete(state.Pending, id)
		}
	}
	state.Admin, state.Members = admin, members
	if err := p.saveState(channel.Id, state); err != nil {
		return err
	}
	if roleChanged {
		p.auditChannelTransition(channel, admin)
	}
	for userID, targetAdmin := range state.Pending {
		if !p.getConfiguration().Enabled {
			return nil
		}
		if err := p.updateMember(channel, userID, targetAdmin); err != nil {
			p.reportError("Could not update "+p.definition.Name+" channel preferences", "channel_id", channel.Id, "user_id", userID, "error", err)
			continue
		}
		delete(state.Pending, userID)
	}
	return p.saveState(channel.Id, state)
}

func (p *Feature) updateMember(channel *model.Channel, userID string, admin bool) error {
	config := p.getConfiguration()
	if !config.Enabled || (channel.Name == model.DefaultChannelName && !config.IncludeTownSquare) {
		return errors.New("notification handling disabled")
	}
	botMember, err := p.api.GetChannelMember(channel.Id, p.botID)
	if err != nil {
		return err
	}
	if botMember == nil || botMember.SchemeAdmin != admin {
		return errors.New("bot channel-admin status changed")
	}
	user, err := p.api.GetUser(userID)
	if err != nil {
		if err.StatusCode == http.StatusNotFound {
			return nil
		}
		return err
	}
	if user == nil {
		return errors.New("user lookup returned no user")
	}
	if user.IsBot {
		return nil
	}
	_, err = p.api.GetChannelMember(channel.Id, userID)
	if err != nil {
		if err.StatusCode == http.StatusNotFound {
			return nil
		}
		return err
	}
	config = p.getConfiguration()
	if !config.Enabled || (channel.Name == model.DefaultChannelName && !config.IncludeTownSquare) {
		return errors.New("channel selector handling disabled")
	}
	err = p.definition.UpdateMember(p.api, channel.Id, userID, admin)
	if err != nil {
		return err
	}
	return nil
}

func (p *Feature) reconcile() error {
	return p.reconcileWithInitialRoles(nil)
}

func (p *Feature) reconcileWithInitialRoles(initialRoles map[string]bool) error {
	data, appErr := p.api.KVGet(p.definition.IndexKey)
	if appErr != nil {
		return appErr
	}
	baseline := data == nil
	known := make(map[string]bool)
	if !baseline {
		if err := json.Unmarshal(data, &known); err != nil {
			return fmt.Errorf("decode channel index: %w", err)
		}
	}
	teams, appErr := p.api.GetTeamsForUser(p.botID)
	if appErr != nil {
		return appErr
	}
	current := make(map[string]bool)
	for _, team := range teams {
		channels, err := p.api.GetChannelsForTeamForUser(team.Id, p.botID, false)
		if err != nil {
			return err
		}
		for _, channel := range channels {
			if channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate {
				continue
			}
			current[channel.Id] = true
			channelBaseline := baseline
			if !baseline && known[channel.Id] {
				state, err := p.loadState(channel.Id)
				if err != nil {
					return err
				}
				channelBaseline = state == nil
			}
			var initialRole *bool
			if baseline && initialRoles != nil {
				role := initialRoles[channel.Id]
				initialRole = &role
			}
			if err := p.reconcileChannelWithInitialRole(channel, channelBaseline, initialRole); err != nil {
				p.reportError("Could not reconcile "+p.definition.Name+" channel", "channel_id", channel.Id, "error", err)
				return err
			}
		}
	}
	if !p.getConfiguration().Enabled {
		return nil
	}
	encoded, err := json.Marshal(current)
	if err != nil {
		return err
	}
	for channelID := range known {
		if !current[channelID] && strings.TrimSpace(channelID) != "" {
			if appErr := p.api.KVDelete(p.definition.ChannelPrefix + channelID); appErr != nil {
				return appErr
			}
		}
	}
	if appErr := p.api.KVSet(p.definition.IndexKey, encoded); appErr != nil {
		return appErr
	}
	return nil
}
