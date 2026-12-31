package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/httputil"
	"github.com/mattermost/mattermost/server/public/model"
)

const (
	postSearchAction      = "post_search"
	postSearchLimit       = 100
	postSearchMaxPattern  = 1000
	postSearchMaxChannels = 1000
	postSearchMaxTeams    = 100
)

var (
	postSearchTimeout  = 2 * time.Minute
	postSearchPageSize = 200
)

type postSearchRequest struct {
	Pattern    string   `json:"pattern"`
	TeamIDs    []string `json:"team_ids"`
	ChannelIDs []string `json:"channel_ids"`
}

type postSearchResult struct {
	ID        string `json:"id"`
	TeamID    string `json:"team_id"`
	Team      string `json:"team"`
	ChannelID string `json:"channel_id"`
	Channel   string `json:"channel"`
	UserID    string `json:"user_id"`
	Username  string `json:"username"`
	CreateAt  int64  `json:"create_at"`
	Message   string `json:"message"`
	Permalink string `json:"permalink"`
}

func (p *Plugin) serveAdminPostSearch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	userID := r.Header.Get("Mattermost-User-Id")
	if userID == "" {
		fail(http.StatusUnauthorized, "Sign in to use the admin dashboard.")
		return
	}
	if !p.API.HasPermissionTo(userID, model.PermissionManageSystem) {
		fail(http.StatusForbidden, "Only system admins can access the admin dashboard.")
		return
	}
	if !p.getConfiguration().PostSearchEnabled {
		fail(http.StatusServiceUnavailable, "This feature is disabled.")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	var input postSearchRequest
	if httputil.DecodeStrict(http.MaxBytesReader(w, r.Body, 64<<10), &input) != nil {
		fail(http.StatusBadRequest, "Invalid search request.")
		return
	}
	if strings.TrimSpace(input.Pattern) == "" || len(input.Pattern) > postSearchMaxPattern {
		fail(http.StatusBadRequest, fmt.Sprintf("Enter a regular expression of at most %d characters.", postSearchMaxPattern))
		return
	}
	pattern, err := regexp.Compile(input.Pattern)
	if err != nil {
		fail(http.StatusBadRequest, "Invalid regular expression: "+err.Error())
		return
	}
	if len(input.TeamIDs)+len(input.ChannelIDs) == 0 {
		fail(http.StatusBadRequest, "Choose at least one team or channel.")
		return
	}
	if len(input.TeamIDs) > postSearchMaxTeams || len(input.ChannelIDs) > postSearchMaxChannels {
		fail(http.StatusBadRequest, "Too many teams or channels were selected.")
		return
	}
	channels, status, message := p.postSearchChannels(input)
	if message != "" {
		fail(status, message)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), postSearchTimeout)
	defer cancel()
	results, truncated, scanErr := p.searchPosts(ctx, pattern, channels)
	timedOut := ctx.Err() != nil
	if scanErr != nil && !timedOut {
		p.reportError("Post search failed", "error", scanErr)
		fail(http.StatusInternalServerError, "Could not read posts. Try again.")
		return
	}
	p.audit(fmt.Sprintf("Post search by %s in %d channels returned %d posts.\nPattern: `%s`", userID, len(channels), len(results), strings.ReplaceAll(input.Pattern, "`", "'")))
	_ = json.NewEncoder(w).Encode(map[string]any{
		"results": results, "channels": len(channels), "limit": postSearchLimit,
		"truncated": truncated, "timed_out": timedOut,
	})
}

// postSearchChannels resolves the union of the selected channels and the
// active public channels of the selected teams.
func (p *Plugin) postSearchChannels(input postSearchRequest) ([]*model.Channel, int, string) {
	channels := []*model.Channel{}
	add := func(channel *model.Channel) {
		if !slices.ContainsFunc(channels, func(known *model.Channel) bool { return known.Id == channel.Id }) {
			channels = append(channels, channel)
		}
	}
	for _, teamID := range input.TeamIDs {
		if _, err := p.activeTeam(teamID); err != nil {
			return nil, http.StatusBadRequest, "Choose active teams."
		}
		for page := 0; ; page++ {
			public, err := p.API.GetPublicChannelsForTeam(teamID, page, 100)
			if err != nil {
				return nil, http.StatusInternalServerError, "Could not list the team's channels."
			}
			for _, channel := range public {
				if channel != nil && channel.DeleteAt == 0 && channel.Type == model.ChannelTypeOpen {
					add(channel)
				}
			}
			if len(public) < 100 {
				break
			}
		}
	}
	for _, channelID := range input.ChannelIDs {
		channel, err := p.API.GetChannel(channelID)
		if err != nil || channel == nil || channel.TeamId == "" ||
			(channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate) {
			return nil, http.StatusBadRequest, "Choose public or private team channels."
		}
		add(channel)
	}
	if len(channels) > postSearchMaxChannels {
		return nil, http.StatusBadRequest, fmt.Sprintf("The selection includes more than %d channels. Narrow it before retrying.", postSearchMaxChannels)
	}
	return channels, 0, ""
}

// searchPosts returns the newest matching posts across the channels. Channels
// are scanned newest-first, so a channel stops once its posts are older than
// every kept result.
func (p *Plugin) searchPosts(ctx context.Context, pattern *regexp.Regexp, channels []*model.Channel) ([]postSearchResult, bool, error) {
	var matches []*model.Post
	truncated := false
	channelByID := map[string]*model.Channel{}
	for _, channel := range channels {
		channelByID[channel.Id] = channel
		before := ""
	scan:
		for {
			if ctx.Err() != nil {
				break
			}
			var list *model.PostList
			var err *model.AppError
			if before == "" {
				list, err = p.API.GetPostsForChannel(channel.Id, 0, postSearchPageSize)
			} else {
				list, err = p.API.GetPostsBefore(channel.Id, before, 0, postSearchPageSize)
			}
			if err != nil {
				if ctx.Err() != nil {
					break
				}
				return nil, false, err
			}
			if list == nil || len(list.Order) == 0 {
				break
			}
			for _, id := range list.Order {
				post := list.Posts[id]
				if post == nil {
					continue
				}
				if len(matches) == postSearchLimit && post.CreateAt < matches[postSearchLimit-1].CreateAt {
					truncated = true
					break scan
				}
				if post.DeleteAt != 0 || strings.HasPrefix(post.Type, model.PostSystemMessagePrefix) || !pattern.MatchString(post.Message) {
					continue
				}
				index, _ := slices.BinarySearchFunc(matches, post, func(kept, candidate *model.Post) int {
					return int(candidate.CreateAt - kept.CreateAt)
				})
				matches = slices.Insert(matches, index, post)
				if len(matches) > postSearchLimit {
					matches = matches[:postSearchLimit]
					truncated = true
				}
			}
			if len(list.Order) < postSearchPageSize {
				break
			}
			before = list.Order[len(list.Order)-1]
		}
	}
	return p.postSearchResults(matches, channelByID), truncated, nil
}

func (p *Plugin) postSearchResults(posts []*model.Post, channels map[string]*model.Channel) []postSearchResult {
	siteURL := ""
	if config := p.API.GetConfig(); config != nil && config.ServiceSettings.SiteURL != nil {
		siteURL = strings.TrimRight(*config.ServiceSettings.SiteURL, "/")
	}
	teams := map[string]*model.Team{}
	usernames := map[string]string{}
	results := make([]postSearchResult, 0, len(posts))
	for _, post := range posts {
		channel := channels[post.ChannelId]
		team, ok := teams[channel.TeamId]
		if !ok {
			team, _ = p.API.GetTeam(channel.TeamId)
			teams[channel.TeamId] = team
		}
		username, ok := usernames[post.UserId]
		if !ok {
			if user, err := p.API.GetUser(post.UserId); err == nil && user != nil {
				username = user.Username
			}
			usernames[post.UserId] = username
		}
		result := postSearchResult{
			ID: post.Id, TeamID: channel.TeamId, ChannelID: channel.Id, Channel: channel.DisplayName,
			UserID: post.UserId, Username: username, CreateAt: post.CreateAt, Message: post.Message,
		}
		if team != nil {
			result.Team = team.DisplayName
			result.Permalink = siteURL + "/" + team.Name + "/pl/" + post.Id
		}
		results = append(results, result)
	}
	return results
}
