package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mentions"
	"github.com/mattermost/mattermost/server/public/model"
)

type digestMessage struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	CreatedAt int64  `json:"created_at"`
	New       bool   `json:"new"`
}

type digestCandidate struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Messages   []digestMessage `json:"messages"`
	Title      string          `json:"title,omitempty"`
	Text       string          `json:"text,omitempty"`
	Context    string          `json:"context,omitempty"`
	SourceText string          `json:"-"`
	ChannelID  string          `json:"-"`
	TeamName   string          `json:"-"`
	RootID     string          `json:"-"`
	ReplyIDs   []string        `json:"-"`
}

type digestTranslation struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

type digestResult struct {
	ID      string `json:"id"`
	Verdict string `json:"verdict"`
	// Category, Rank and ReminderOf are only meaningful for included recent candidates.
	Category   string            `json:"category,omitempty"`
	Rank       int               `json:"rank,omitempty"`
	ReminderOf string            `json:"reminder_of,omitempty"`
	SV         digestTranslation `json:"sv"`
	EN         digestTranslation `json:"en"`
}

type digestResponse struct {
	Items []digestResult `json:"items"`
}

var digestCategories = []string{"studies", "events", "industry", "recruiting", "reminders", "misc"}

func isChannelMention(message string) bool {
	return slices.Contains(mentions.Global(message), "@channel")
}

// groupThreads selects new roots and channel-mention replies, while preserving
// recent qualifying replies as context for every selected thread.
func groupThreads(posts []*model.Post, roots map[string]*model.Post, since, until, contextSince int64, botIDs ...string) ([]digestCandidate, error) {
	newThreads := make(map[string]bool)
	for _, post := range posts {
		if post == nil || post.DeleteAt != 0 || slices.Contains(botIDs, post.UserId) || post.CreateAt < since || post.CreateAt >= until ||
			strings.HasPrefix(post.Type, "system") || strings.TrimSpace(post.Message) == "" {
			continue
		}
		if post.RootId == "" {
			newThreads[post.Id] = true
		} else if isChannelMention(post.Message) {
			newThreads[post.RootId] = true
		}
	}
	ids := make([]string, 0, len(newThreads))
	for id := range newThreads {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	candidates := make([]digestCandidate, 0, len(ids))
	for _, id := range ids {
		root := roots[id]
		if root == nil || root.DeleteAt != 0 || root.RootId != "" || slices.Contains(botIDs, root.UserId) {
			return nil, fmt.Errorf("required root post %s is unavailable", id)
		}
		item := digestCandidate{
			ID: "post:" + id, Kind: "recent", ChannelID: root.ChannelId, RootID: id,
			Messages: []digestMessage{{ID: root.Id, Text: root.Message, CreatedAt: root.CreateAt, New: root.CreateAt >= since && root.CreateAt < until}},
		}
		for _, post := range posts {
			if post == nil || post.RootId != id || post.ChannelId != root.ChannelId || post.DeleteAt != 0 ||
				slices.Contains(botIDs, post.UserId) || post.CreateAt < contextSince || post.CreateAt >= until || !isChannelMention(post.Message) {
				continue
			}
			item.Messages = append(item.Messages, digestMessage{
				ID: post.Id, Text: post.Message, CreatedAt: post.CreateAt, New: post.CreateAt >= since,
			})
			if post.CreateAt >= since {
				item.ReplyIDs = append(item.ReplyIDs, post.Id)
			}
		}
		slices.SortFunc(item.Messages[1:], func(a, b digestMessage) int {
			if a.CreatedAt < b.CreatedAt {
				return -1
			}
			if a.CreatedAt > b.CreatedAt {
				return 1
			}
			return strings.Compare(a.ID, b.ID)
		})
		slices.Sort(item.ReplyIDs)
		candidates = append(candidates, item)
	}
	return candidates, nil
}

func validateDigestLanguages(languages []string) error {
	if len(languages) == 0 {
		return fmt.Errorf("at least one digest language is required")
	}
	seen := map[string]bool{}
	for _, language := range languages {
		if (language != "sv" && language != "en") || seen[language] {
			return fmt.Errorf("invalid or duplicate digest language %q", language)
		}
		seen[language] = true
	}
	return nil
}

func parseDigestResponse(raw string, candidates []digestCandidate, languages []string) ([]digestResult, error) {
	if err := validateDigestLanguages(languages); err != nil {
		return nil, err
	}
	raw = strings.TrimSpace(raw)
	if header, body, ok := strings.Cut(raw, "\n"); ok {
		header = strings.TrimSpace(header)
		if header == "```" || strings.EqualFold(header, "```json") {
			if end := strings.LastIndex(body, "\n"); end >= 0 && strings.TrimSpace(body[end+1:]) == "```" {
				raw = body[:end]
			}
		}
	}
	var response digestResponse
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&response); err != nil {
		return nil, fmt.Errorf("decode digest response: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err == nil {
		return nil, fmt.Errorf("digest response contains trailing JSON")
	} else if err != io.EOF {
		return nil, fmt.Errorf("decode trailing digest response: %w", err)
	}
	expected := make(map[string]digestCandidate, len(candidates))
	for _, candidate := range candidates {
		if _, exists := expected[candidate.ID]; candidate.ID == "" || exists {
			return nil, fmt.Errorf("invalid or duplicate candidate ID")
		}
		expected[candidate.ID] = candidate
	}
	found := make(map[string]bool, len(response.Items))
	for _, item := range response.Items {
		candidate, exists := expected[item.ID]
		if !exists || found[item.ID] {
			return nil, fmt.Errorf("unexpected or duplicate result ID %q", item.ID)
		}
		found[item.ID] = true
		if item.Verdict != "current" && item.Verdict != "outdated" && item.Verdict != "uncertain" && item.Verdict != "irrelevant" {
			return nil, fmt.Errorf("invalid verdict for %s", item.ID)
		}
		if item.Verdict == "irrelevant" && candidate.Kind != "recent" {
			return nil, fmt.Errorf("irrelevant verdict for non-recent candidate %s", item.ID)
		}
		if item.ReminderOf != "" {
			if _, exists := expected[item.ReminderOf]; !exists || item.ReminderOf == item.ID {
				return nil, fmt.Errorf("invalid reminder reference for %s", item.ID)
			}
		}
		if item.Verdict != "outdated" && item.Verdict != "irrelevant" {
			if candidate.Kind == "recent" && !slices.Contains(digestCategories, item.Category) {
				return nil, fmt.Errorf("invalid category for %s", item.ID)
			}
			if item.Rank < 0 {
				return nil, fmt.Errorf("invalid rank for %s", item.ID)
			}
			for _, language := range languages {
				translation := item.EN
				if language == "sv" {
					translation = item.SV
				}
				if strings.TrimSpace(translation.Title) == "" || strings.TrimSpace(translation.Text) == "" {
					return nil, fmt.Errorf("missing %s summary for %s", language, item.ID)
				}
			}
		}
	}
	if len(found) != len(expected) {
		return nil, fmt.Errorf("digest response omitted candidates")
	}
	return response.Items, nil
}

func digestPlainText(text string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(text) {
		switch {
		case r == '@':
			b.WriteString("@\u200b")
		case r == '.':
			b.WriteString(".\u200b")
		case r == '\\' || strings.ContainsRune("*_~`[]()<>#!|", r):
			b.WriteByte('\\')
			b.WriteRune(r)
		case unicode.IsControl(r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return strings.ReplaceAll(b.String(), "://", ":\u200b//")
}

func digestWindow(cadence string, last, now time.Time) (time.Time, bool) {
	initial, maxAge := 24*time.Hour, 48*time.Hour
	if cadence == "weekly" {
		initial, maxAge = 7*24*time.Hour, 14*24*time.Hour
	}
	if last.IsZero() {
		return now.Add(-initial), false
	}
	if last.Before(now.Add(-maxAge)) {
		return now.Add(-maxAge), true
	}
	return last, false
}
