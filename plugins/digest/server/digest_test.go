package main

import (
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

func TestGroupThreadsIncludesRecentChannelReplyOnOldRoot(t *testing.T) {
	root := &model.Post{Id: "root", ChannelId: "channel", CreateAt: 1, Message: "Original"}
	old := &model.Post{Id: "old", RootId: "root", ChannelId: "channel", CreateAt: 80, Message: "@channel an earlier update"}
	reply := &model.Post{Id: "new", RootId: "root", ChannelId: "channel", CreateAt: 110, Message: "@channel sign up today"}
	ordinary := &model.Post{Id: "ordinary", RootId: "root", ChannelId: "channel", CreateAt: 120, Message: "thanks"}
	items, err := groupThreads([]*model.Post{root, old, reply, ordinary}, map[string]*model.Post{"root": root}, 100, 130, 50, "bot")
	if err != nil || len(items) != 1 || len(items[0].Messages) != 3 || len(items[0].ReplyIDs) != 1 ||
		items[0].ReplyIDs[0] != "new" || items[0].Messages[1].New || !items[0].Messages[2].New {
		t.Fatalf("unexpected thread selection: %+v, %v", items, err)
	}
	if _, err := groupThreads([]*model.Post{reply}, nil, 100, 130, 50, "bot"); err == nil {
		t.Fatal("missing root should fail")
	}
}

func TestDigestResponseRequiresCompleteBilingualResults(t *testing.T) {
	candidates := []digestCandidate{{ID: "post:1"}, {ID: "post:2"}}
	valid := `{"items":[{"id":"post:1","verdict":"uncertain","category":"misc","sv":{"title":"Hej","text":"Text"},"en":{"title":"Hi","text":"Text"}},{"id":"post:2","verdict":"outdated","sv":{"title":"","text":""},"en":{"title":"","text":""}}]}`
	if _, err := parseDigestResponse(valid, candidates, []string{"sv", "en"}); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"items":[]}`,
		strings.Replace(valid, `"post:2"`, `"post:1"`, 1),
		strings.Replace(valid, `"uncertain"`, `"unknown"`, 1),
		valid + ` {}`,
	} {
		if _, err := parseDigestResponse(raw, candidates, []string{"sv", "en"}); err == nil {
			t.Errorf("accepted invalid response: %s", raw)
		}
	}
}

func TestDigestResponseAcceptsFencedJSONWithoutRelaxingValidation(t *testing.T) {
	candidates := []digestCandidate{{ID: "post:1", Kind: "recent"}}
	valid := `{"items":[{"id":"post:1","verdict":"current","category":"misc","rank":1,"en":{"title":"Title","text":"Text with ` + "`" + `backticks` + "`" + `"}}]}`
	for name, raw := range map[string]string{
		"json fence":  "```json\n" + valid + "\n```",
		"plain fence": " \n```\n" + valid + "\n```\n ",
		"CRLF fence":  "```JSON\r\n" + valid + "\r\n```",
		"unfenced":    valid,
	} {
		t.Run(name, func(t *testing.T) {
			items, err := parseDigestResponse(raw, candidates, []string{"en"})
			if err != nil || len(items) != 1 || items[0].EN.Text != "Text with `backticks`" {
				t.Fatalf("unexpected result: %+v, %v", items, err)
			}
		})
	}
	for name, raw := range map[string]string{
		"missing fence":        "```json\n" + valid,
		"wrong language":       "```javascript\n" + valid + "\n```",
		"prose before":         "Here is the JSON:\n```json\n" + valid + "\n```",
		"prose after":          "```json\n" + valid + "\n```\nDone",
		"multiple documents":   "```json\n" + valid + "\n{}\n```",
		"unknown field":        "```json\n" + strings.Replace(valid, `"items":`, `"extra":1,"items":`, 1) + "\n```",
		"missing candidate":    "```json\n{\"items\":[]}\n```",
		"multiple code blocks": "```json\n" + valid + "\n```\n```json\n" + valid + "\n```",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseDigestResponse(raw, candidates, []string{"en"}); err == nil {
				t.Fatal("accepted invalid response")
			}
		})
	}
}

func TestDigestResponseValidatesIrrelevantVerdict(t *testing.T) {
	candidates := []digestCandidate{{ID: "post:1", Kind: "recent"}, {ID: "current:1", Kind: "current"}}
	valid := `{"items":[{"id":"post:1","verdict":"irrelevant"},{"id":"current:1","verdict":"uncertain","en":{"title":"Title","text":"Text"}}]}`
	if _, err := parseDigestResponse(valid, candidates, []string{"en"}); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"items":[{"id":"post:1","verdict":"irrelevant"},{"id":"current:1","verdict":"irrelevant"}]}`,
		`{"items":[{"id":"post:1","verdict":"irrelevant"}]}`,
		`{"items":[{"id":"post:1","verdict":"uncertain","category":"misc"},{"id":"current:1","verdict":"outdated"}]}`,
	} {
		if _, err := parseDigestResponse(raw, candidates, []string{"en"}); err == nil {
			t.Errorf("accepted invalid response: %s", raw)
		}
	}
}

func TestDigestWindowCapsRecoveryIndependently(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 15, 0, 0, time.UTC)
	timing, err := parseDigestTiming(configuration{})
	if err != nil {
		t.Fatal(err)
	}
	start, missed := digestWindow(timing, "daily", now.Add(-10*24*time.Hour), now)
	if !missed || !start.Equal(now.Add(-48*time.Hour)) {
		t.Fatalf("daily: %s, missed=%v", start, missed)
	}

	start, missed = digestWindow(timing, "weekly", time.Time{}, now)
	if missed || !start.Equal(now.Add(-7*24*time.Hour)) {
		t.Fatalf("weekly: %s, missed=%v", start, missed)
	}
}

func TestChannelMentionsExcludeCodeAndSimilarText(t *testing.T) {
	for _, test := range []struct {
		text string
		want bool
	}{
		{"@channel reminder", true},
		{"`@channel` example", false},
		{"person@channel.example", false},
		{"@here reminder", false},
	} {
		if got := isChannelMention(test.text); got != test.want {
			t.Errorf("isChannelMention(%q) = %v, want %v", test.text, got, test.want)
		}
	}
}
