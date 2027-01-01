package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/emoji"
	"github.com/mattermost/mattermost/server/public/model"
)

type reactionChannelRule struct {
	PostID     string   `json:"post_id"`
	Emojis     []string `json:"emojis"`
	ChannelIDs []string `json:"channel_ids"`
}

func prepareReactionChannelRules(config *configuration) error {
	config.ReactionChannels = slices.Clone(config.ReactionChannels)
	for i := range config.ReactionChannels {
		rule := &config.ReactionChannels[i]
		rule.PostID = strings.TrimSpace(rule.PostID)
		rule.Emojis = slices.Clone(rule.Emojis)
		rule.ChannelIDs = slices.Clone(rule.ChannelIDs)
		if !config.ReactionChannelsEnabled {
			continue
		}
		if rule.PostID == "" || len(rule.Emojis) == 0 || len(rule.ChannelIDs) == 0 {
			return fmt.Errorf("reaction channel entry %d requires a post ID, emoji names and at least one channel", i+1)
		}
		for j, value := range rule.Emojis {
			name, err := emoji.ParseName(value)
			if err != nil {
				return fmt.Errorf("reaction channel entry %d requires emoji names in :name: format without whitespace", i+1)
			}
			rule.Emojis[j] = name
		}
		for _, channelID := range rule.ChannelIDs {
			if strings.TrimSpace(channelID) == "" {
				return fmt.Errorf("reaction channel entry %d contains an empty channel ID", i+1)
			}
		}
	}
	return nil
}

func (p *Plugin) addReactorToChannels(reaction *model.Reaction, config *configuration) {
	if reaction.PostId == "" || reaction.EmojiName == "" || reaction.UserId == "" {
		return
	}
	seen := make(map[string]bool)
	for i, rule := range config.ReactionChannels {
		if rule.PostID != reaction.PostId || !slices.Contains(rule.Emojis, reaction.EmojiName) {
			continue
		}
		for _, channelID := range rule.ChannelIDs {
			if seen[channelID] {
				continue
			}
			seen[channelID] = true
			if !p.getConfiguration().ReactionChannelsEnabled {
				return
			}
			if p.joinReactionChannel(i+1, reaction.PostId, channelID, reaction.UserId) == reactionJoinAdded {
				p.audit(fmt.Sprintf("Added user `%s` to channel `%s` after reacting to post `%s`.", reaction.UserId, channelID, reaction.PostId))
			}
		}
	}
}

type reactionJoin int

const (
	reactionJoinFailed reactionJoin = iota
	reactionJoinExisting
	reactionJoinAdded
)

// joinReactionChannel adds a reactor to a reaction channel entry's channel and
// reports failures. It is shared by the reaction hook and the dashboard backfill.
func (p *Plugin) joinReactionChannel(entry int, postID, channelID, userID string) reactionJoin {
	member, err := p.API.GetChannelMember(channelID, userID)
	if err == nil && member != nil {
		return reactionJoinExisting
	}
	if err == nil || err.StatusCode != http.StatusNotFound {
		if err == nil {
			err = model.NewAppError("reaction_channels", "missing_member", nil, "", http.StatusInternalServerError)
		}
		p.reportError("Could not check reaction channel membership", "entry", entry, "post_id", postID, "channel_id", channelID, "user_id", userID, "error", err)
		return reactionJoinFailed
	}
	if _, err := p.API.AddChannelMember(channelID, userID); err != nil {
		if member, memberErr := p.API.GetChannelMember(channelID, userID); memberErr == nil && member != nil {
			return reactionJoinExisting
		}
		p.reportError("Could not add reactor to channel", "entry", entry, "post_id", postID, "channel_id", channelID, "user_id", userID, "error", err)
		return reactionJoinFailed
	}
	return reactionJoinAdded
}
