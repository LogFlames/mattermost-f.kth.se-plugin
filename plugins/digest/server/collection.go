package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const digestPageSize = 100

func digestPostDeleted(post *model.Post, appErr *model.AppError) bool {
	return appErr != nil && appErr.StatusCode == http.StatusNotFound ||
		appErr == nil && post != nil && post.DeleteAt != 0
}

func (p *Plugin) siteURL() (string, error) {
	config := p.API.GetConfig()
	if config == nil || config.ServiceSettings.SiteURL == nil || strings.TrimSpace(*config.ServiceSettings.SiteURL) == "" {
		return "", fmt.Errorf("Mattermost SiteURL is required for digest links")
	}
	return strings.TrimRight(*config.ServiceSettings.SiteURL, "/"), nil
}

func (p *Plugin) channelPosts(channelID string, since int64) ([]*model.Post, error) {
	seen := map[string]*model.Post{}
	for page := 0; ; page++ {
		list, appErr := p.API.GetPostsForChannel(channelID, page, digestPageSize)
		if appErr != nil {
			return nil, fmt.Errorf("load posts for channel %s: %w", channelID, appErr)
		}
		if list == nil {
			return nil, fmt.Errorf("empty post listing for channel %s", channelID)
		}
		for id, post := range list.Posts {
			if post != nil {
				seen[id] = post
			}
		}
		if len(list.Order) < digestPageSize {
			break
		}
		if since > 0 {
			oldest, ok := list.Posts[list.Order[len(list.Order)-1]]
			if !ok || oldest == nil {
				return nil, fmt.Errorf("post page for channel %s is inconsistent", channelID)
			}
			if oldest.CreateAt < since {
				break
			}
		}
	}
	posts := make([]*model.Post, 0, len(seen))
	for _, post := range seen {
		posts = append(posts, post)
	}
	slices.SortFunc(posts, func(a, b *model.Post) int {
		if a.CreateAt != b.CreateAt {
			if a.CreateAt < b.CreateAt {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Id, b.Id)
	})
	return posts, nil
}

func (p *Plugin) collectRecent(config configuration, botID, cadence, language string, since, until time.Time) ([]digestCandidate, error) {
	timing, err := parseDigestTiming(config)
	if err != nil {
		return nil, err
	}
	_, maxAge := timing.window(cadence)
	contextSince := until.Add(-maxAge)
	var sourceChannels []string
	switch language {
	case "sv":
		sourceChannels = config.SourceChannelsSV
	case "en":
		sourceChannels = config.SourceChannelsEN
	default:
		return nil, fmt.Errorf("invalid digest language %q", language)
	}
	var candidates []digestCandidate
	for _, channelID := range sourceChannels {
		channel, err := publicSource(p.API, channelID)
		if err != nil {
			return nil, err
		}
		team, appErr := p.API.GetTeam(channel.TeamId)
		if appErr != nil || team == nil {
			return nil, fmt.Errorf("load team for source channel %s: %v", channelID, appErr)
		}
		posts, err := p.channelPosts(channelID, contextSince.UnixMilli())
		if err != nil {
			return nil, err
		}
		roots := make(map[string]*model.Post)
		deletedRoots := make(map[string]bool)
		for _, post := range posts {
			if post.RootId == "" {
				if post.DeleteAt != 0 {
					deletedRoots[post.Id] = true
				} else {
					roots[post.Id] = post
				}
			}
		}
		for _, post := range posts {
			if post.RootId == "" || roots[post.RootId] != nil || deletedRoots[post.RootId] || post.DeleteAt != 0 || post.CreateAt < since.UnixMilli() ||
				post.CreateAt >= until.UnixMilli() || !isChannelMention(post.Message) {
				continue
			}
			root, rootErr := p.API.GetPost(post.RootId)
			if digestPostDeleted(root, rootErr) {
				deletedRoots[post.RootId] = true
				continue
			}
			if rootErr != nil || root == nil || root.ChannelId != channelID {
				return nil, fmt.Errorf("load root %s in channel %s: %v", post.RootId, channelID, rootErr)
			}
			roots[root.Id] = root
		}
		posts = slices.DeleteFunc(posts, func(post *model.Post) bool {
			return deletedRoots[post.RootId]
		})
		swedishBotID, englishBotID := p.publicationBots()
		grouped, err := groupThreads(posts, roots, since.UnixMilli(), until.UnixMilli(), contextSince.UnixMilli(), botID, swedishBotID, englishBotID)
		if err != nil {
			return nil, err
		}
		for i := range grouped {
			grouped[i].TeamName = team.Name
		}
		candidates = append(candidates, grouped...)
	}
	return candidates, nil
}

func (p *Plugin) collectCurrent(config configuration, botID, siteURL, cadence string, publication time.Time) ([]digestCandidate, error) {
	channel, appErr := p.API.GetChannel(config.CurrentChannel)
	if appErr != nil || channel == nil || channel.Type != model.ChannelTypePrivate || channel.DeleteAt != 0 {
		return nil, fmt.Errorf("current-information channel must remain private and active: %v", appErr)
	}
	posts, err := p.channelPosts(config.CurrentChannel, 0)
	if err != nil {
		return nil, err
	}
	var candidates []digestCandidate
	swedishBotID, englishBotID := p.publicationBots()
	for _, post := range posts {
		if post.RootId != "" || post.UserId == botID || post.UserId == swedishBotID || post.UserId == englishBotID ||
			post.DeleteAt != 0 || strings.HasPrefix(post.Type, "system") {
			continue
		}
		item, parseErr := parseCurrentInfo(post.Message, siteURL, publication.Location())
		if parseErr != nil {
			if feedbackErr := p.currentInfoFeedback(post, currentInfo{}, parseErr, siteURL, publication); feedbackErr != nil {
				return nil, feedbackErr
			}
			continue
		}
		var linked *model.Post
		if item.postID != "" {
			linked, appErr = p.API.GetPost(item.postID)
			if appErr != nil && appErr.StatusCode != http.StatusNotFound {
				return nil, fmt.Errorf("load linked post %s for current-information item %s: %w", item.postID, post.Id, appErr)
			}
			if appErr != nil || linked == nil || linked.DeleteAt != 0 {
				reason := fmt.Errorf("linked post is unavailable")
				if feedbackErr := p.currentInfoFeedback(post, currentInfo{}, reason, siteURL, publication); feedbackErr != nil {
					return nil, feedbackErr
				}
				continue
			}
		}
		if err := p.currentInfoFeedback(post, item, nil, siteURL, publication); err != nil {
			return nil, err
		}
		if !item.matches(cadence, publication) {
			continue
		}
		candidate := digestCandidate{
			ID: "current:" + post.Id, Kind: "current",
			Title: item.title, Text: item.text, Context: item.context, SourceText: post.Message,
		}
		if linked != nil {
			linkChannel, linkErr := p.API.GetChannel(linked.ChannelId)
			if linkErr != nil || linkChannel == nil || linkChannel.TeamId == "" {
				return nil, fmt.Errorf("load linked channel for item %s: %v", post.Id, linkErr)
			}
			team, teamErr := p.API.GetTeam(linkChannel.TeamId)
			if teamErr != nil || team == nil {
				return nil, fmt.Errorf("load linked team for item %s: %v", post.Id, teamErr)
			}
			candidate.RootID, candidate.TeamName, candidate.ChannelID = linked.Id, team.Name, linked.ChannelId
			candidate.Messages = []digestMessage{{ID: linked.Id, Text: linked.Message, CreatedAt: linked.CreateAt, New: true}}
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}
