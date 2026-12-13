package main

import (
	"strings"
	"testing"
	"time"
)

func TestCurrentInfoDatesAndCadence(t *testing.T) {
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		t.Fatal(err)
	}
	item, err := parseCurrentInfo("07-12-2026 daily\n2026-12-10 weekly\nTitle\nDetails", "https://mattermost.example", location)
	if err != nil {
		t.Fatal(err)
	}
	monday := time.Date(2026, 12, 7, 17, 23, 0, 0, location)
	if !item.matches("daily", monday) || !item.matches("weekly", monday) ||
		item.matches("daily", monday.AddDate(0, 0, 3)) || item.matches("weekly", monday.AddDate(0, 0, 7)) {
		t.Fatal("incorrect date or cadence matching")
	}
	both, err := parseCurrentInfo("07-12-2026\nTitle\nDetails", "https://mattermost.example", location)
	if err != nil || !both.matches("daily", monday) || !both.matches("weekly", monday) {
		t.Fatalf("omitted cadence must match both: %v", err)
	}
}

func TestCurrentInfoLocalLinkValidation(t *testing.T) {
	id := strings.Repeat("a", 26)
	item, err := parseCurrentInfo("07-12-2026 both\nhttps://chat.example/team/pl/"+id+"\nRemember registration", "https://chat.example", time.UTC)
	if err != nil || item.postID != id || item.context != "Remember registration" {
		t.Fatalf("unexpected parsed item: %+v %v", item, err)
	}
	for _, link := range []string{
		"https://evil.example/team/pl/" + id,
		"https://chat.example/team/pl/" + id + "?x=y",
		"https://chat.example/team/pl/invalid",
	} {
		if _, err := parseCurrentInfo("07-12-2026\n"+link, "https://chat.example", time.UTC); err == nil {
			t.Errorf("accepted link %q", link)
		}
	}
}
