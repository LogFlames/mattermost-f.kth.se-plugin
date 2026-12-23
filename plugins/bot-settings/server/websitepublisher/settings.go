// Package websitepublisher defines the external website publisher's settings contract.
package websitepublisher

import (
	"context"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/botsettings"
	"github.com/mattermost/mattermost/server/public/model"
)

type Channel struct {
	ChannelID string `json:"channel_id"`
	Language  string `json:"language"`
}

type Committee struct {
	Key           string `json:"key"`
	Emoji         string `json:"emoji"`
	Email         string `json:"email"`
	NameSV        string `json:"name_sv"`
	NameEN        string `json:"name_en"`
	FeaturedMedia int64  `json:"featured_media"`
	botsettings.Permissions
}

type Settings struct {
	Channels     []Channel
	Committees   []Committee
	GlobalUsers  []string
	GlobalGroups []string
}

var keyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Prepare validates and detaches all slices from the configuration loader.
func (s *Settings) Prepare() error {
	s.Channels = slices.Clone(s.Channels)
	s.Committees = slices.Clone(s.Committees)
	s.GlobalUsers = botsettings.Union(s.GlobalUsers)
	s.GlobalGroups = botsettings.Union(s.GlobalGroups)
	if err := (botsettings.Permissions{Users: s.GlobalUsers, Groups: s.GlobalGroups}).Validate(); err != nil {
		return fmt.Errorf("global permissions: %w", err)
	}
	channelIDs := map[string]bool{}
	for i := range s.Channels {
		channel := &s.Channels[i]
		channel.Language = strings.TrimSpace(channel.Language)
		if !model.IsValidId(channel.ChannelID) {
			return fmt.Errorf("channel entry %d requires a valid channel ID", i+1)
		}
		if channel.Language != "sv" && channel.Language != "en" {
			return fmt.Errorf("channel entry %d requires language sv or en", i+1)
		}
		if channelIDs[channel.ChannelID] {
			return fmt.Errorf("channel entry %d repeats a channel ID", i+1)
		}
		channelIDs[channel.ChannelID] = true
	}
	keys, emojis := map[string]bool{}, map[string]bool{}
	for i := range s.Committees {
		committee := &s.Committees[i]
		committee.Key = strings.TrimSpace(committee.Key)
		committee.Emoji = strings.ToLower(strings.TrimSpace(committee.Emoji))
		committee.Email = strings.TrimSpace(committee.Email)
		committee.NameSV = strings.TrimSpace(committee.NameSV)
		committee.NameEN = strings.TrimSpace(committee.NameEN)
		if !keyPattern.MatchString(committee.Key) {
			return fmt.Errorf("committee entry %d requires a lowercase key without whitespace", i+1)
		}
		if !model.IsSystemEmojiName(committee.Emoji) && model.IsValidEmojiName(committee.Emoji) != nil {
			return fmt.Errorf("committee entry %d requires a valid emoji name without colons", i+1)
		}
		address, err := mail.ParseAddress(committee.Email)
		if err != nil || address.Address != committee.Email {
			return fmt.Errorf("committee entry %d requires a plain email address", i+1)
		}
		if committee.NameSV == "" || committee.NameEN == "" || committee.FeaturedMedia <= 0 || committee.FeaturedMedia > 9007199254740991 {
			return fmt.Errorf("committee entry %d requires both display names and a positive safe-integer media ID", i+1)
		}
		if keys[committee.Key] || emojis[committee.Emoji] {
			return fmt.Errorf("committee entry %d repeats a key or emoji", i+1)
		}
		keys[committee.Key], emojis[committee.Emoji] = true, true
		if err := committee.Permissions.Validate(); err != nil {
			return fmt.Errorf("committee entry %d: %w", i+1, err)
		}
		committee.Users = botsettings.Union(committee.Users)
		committee.Groups = botsettings.Union(committee.Groups)
	}
	return nil
}

type GlobalPermissions struct {
	botsettings.Permissions
	ResolvedUsers []string `json:"resolved_users"`
}

type ResolvedCommittee struct {
	Committee
	AuthenticatedUsers []string `json:"authenticated_users"`
}

type Response struct {
	SchemaVersion     int                 `json:"schema_version"`
	Channels          []Channel           `json:"channels"`
	GlobalPermissions GlobalPermissions   `json:"global_permissions"`
	Committees        []ResolvedCommittee `json:"committees"`
}

func (s Settings) Resolve(ctx context.Context, api botsettings.GroupAPI) (Response, error) {
	resolver := botsettings.NewResolver(api)
	global := botsettings.Permissions{Users: s.GlobalUsers, Groups: s.GlobalGroups}
	resolved, err := resolver.Resolve(ctx, global)
	if err != nil {
		return Response{}, fmt.Errorf("global permissions: %w", err)
	}
	response := Response{
		SchemaVersion: 1,
		Channels:      append([]Channel{}, s.Channels...),
		GlobalPermissions: GlobalPermissions{
			Permissions:   botsettings.Permissions{Users: botsettings.Union(global.Users), Groups: botsettings.Union(global.Groups)},
			ResolvedUsers: resolved,
		},
		Committees: []ResolvedCommittee{},
	}
	for _, committee := range s.Committees {
		users, err := resolver.Resolve(ctx, committee.Permissions)
		if err != nil {
			return Response{}, fmt.Errorf("committee %s: %w", committee.Key, err)
		}
		committee.Users = botsettings.Union(committee.Users)
		committee.Groups = botsettings.Union(committee.Groups)
		response.Committees = append(response.Committees, ResolvedCommittee{
			Committee:          committee,
			AuthenticatedUsers: botsettings.Union(resolved, users),
		})
	}
	return response, nil
}
