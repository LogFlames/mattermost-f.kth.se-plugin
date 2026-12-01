package main

import (
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Plugin) filterReactions(post *model.Post, configuration *configuration) (*model.Post, string) {
	// Only works in threads
	if post.RootId == "" {
		return post, ""
	}

	// Check if message starts with @reactions followed by end-of-string or non-alphanumeric
	if !strings.HasPrefix(post.Message, "@reactions") {
		return post, ""
	}
	if len(post.Message) > len("@reactions") {
		next := post.Message[len("@reactions")]
		if (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') || (next >= '0' && next <= '9') || next == '_' {
			return post, ""
		}
	}

	reporting.Debug(p.API, "Expanding reactions mention", "post_id", post.Id, "root_id", post.RootId)

	// Fetch reactions on the root post
	reactions, err := p.API.GetReactions(post.RootId)
	if err != nil {
		p.reportError("Could not load reactions for mention", "post_id", post.Id, "root_id", post.RootId, "error", err.Error())
		return post, ""
	}

	if len(reactions) == 0 {
		reporting.Debug(p.API, "No reactions found for mention", "root_id", post.RootId)
		return post, ""
	}

	// Collect unique user IDs
	userIdSet := make(map[string]bool)
	for _, reaction := range reactions {
		userIdSet[reaction.UserId] = true
	}

	// Resolve usernames
	var usernames []string
	for userId := range userIdSet {
		user, err := p.API.GetUser(userId)
		if err != nil {
			p.reportError("Could not resolve reactor for mention", "root_id", post.RootId, "user_id", userId, "error", err.Error())
			continue
		}
		if user == nil {
			p.reportError("Could not resolve reactor for mention", "root_id", post.RootId, "user_id", userId, "error", "user lookup returned no user")
			continue
		}
		usernames = append(usernames, "@"+user.Username)
	}

	if len(usernames) == 0 {
		reporting.Debug(p.API, "No reactors resolved for mention", "root_id", post.RootId)
		return post, ""
	}

	// Replace the leading @reactions with the expanded mention list
	mentionList := strings.Join(usernames, ":")
	replacement := "[@Alla som har reagerat](" + mentionList + ")"
	post.Message = replacement + post.Message[len("@reactions"):]

	reporting.Debug(p.API, "Expanded reactions mention", "root_id", post.RootId, "reactor_count", len(usernames))
	return post, ""
}
