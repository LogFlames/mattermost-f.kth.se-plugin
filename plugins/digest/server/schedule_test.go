package main

import (
	"testing"
	"time"
)

func TestLatestDigestSlot(t *testing.T) {
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		cadence string
		now     string
		want    string
	}{
		{"daily", "2026-03-29T17:22:59+02:00", "2026-03-28T17:23:00+01:00"},
		{"daily", "2026-03-29T17:23:00+02:00", "2026-03-29T17:23:00+02:00"},
		{"weekly", "2026-12-14T12:14:59+01:00", "2026-12-07T12:15:00+01:00"},
		{"weekly", "2026-12-14T12:15:00+01:00", "2026-12-14T12:15:00+01:00"},
	} {
		now, parseErr := time.Parse(time.RFC3339, test.now)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		slot, slotErr := latestDigestSlot(test.cadence, "", "", "", now, location)
		if slotErr != nil || slot.Format(time.RFC3339) != test.want {
			t.Errorf("%s at %s: got %s, %v; want %s", test.cadence, test.now, slot, slotErr, test.want)
		}
	}
}

func TestLatestDigestSlotUsesConfiguredTimes(t *testing.T) {
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		cadence string
		daily   string
		day     string
		weekly  string
		now     string
		want    string
	}{
		{"daily", "08:05", "wednesday", "09:30", "2026-12-14T08:04:59+01:00", "2026-12-13T08:05:00+01:00"},
		{"daily", "08:05", "wednesday", "09:30", "2026-12-14T08:05:00+01:00", "2026-12-14T08:05:00+01:00"},
		{"weekly", "08:05", "wednesday", "09:30", "2026-12-16T09:29:59+01:00", "2026-12-09T09:30:00+01:00"},
		{"weekly", "08:05", "wednesday", "09:30", "2026-12-16T09:30:00+01:00", "2026-12-16T09:30:00+01:00"},
		{"weekly", "08:05", "wednesday", "09:30", "2026-12-15T10:00:00+01:00", "2026-12-09T09:30:00+01:00"},
	} {
		now, parseErr := time.Parse(time.RFC3339, test.now)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		slot, slotErr := latestDigestSlot(test.cadence, test.daily, test.day, test.weekly, now, location)
		if slotErr != nil || slot.Format(time.RFC3339) != test.want {
			t.Errorf("%s at %s: got %s, %v; want %s", test.cadence, test.now, slot, slotErr, test.want)
		}
	}
}

func TestParseDigestWeekday(t *testing.T) {
	for _, test := range []struct {
		value string
		valid bool
	}{
		{"", true},
		{"monday", true},
		{"sunday", true},
		{"Monday", false},
		{"funday", false},
	} {
		_, err := parseDigestWeekday(test.value)
		if (err == nil) != test.valid {
			t.Errorf("parseDigestWeekday(%q) error = %v, valid = %v", test.value, err, test.valid)
		}
	}
}

func TestParseDigestTime(t *testing.T) {
	for _, test := range []struct {
		value string
		valid bool
	}{
		{"", true},
		{"00:00", true},
		{"23:59", true},
		{"24:00", false},
		{"9:30", false},
		{"09:30 ", false},
	} {
		_, _, err := parseDigestTime(test.value, defaultDailyDigestTime)
		if (err == nil) != test.valid {
			t.Errorf("parseDigestTime(%q) error = %v, valid = %v", test.value, err, test.valid)
		}
	}
}

func TestParseDigestTiming(t *testing.T) {
	timing, err := parseDigestTiming(configuration{})
	if err != nil || timing.Lead != 5*time.Minute || timing.Grace != time.Hour ||
		timing.DailyInitial != 24*time.Hour || timing.DailyMaxAge != 48*time.Hour ||
		timing.WeeklyInitial != 7*24*time.Hour || timing.WeeklyMaxAge != 14*24*time.Hour {
		t.Fatalf("defaults = %+v, %v", timing, err)
	}
	timing, err = parseDigestTiming(configuration{SlotGraceMinutes: "15", WeeklyMaxAgeDays: "30"})
	if err != nil || timing.Grace != 15*time.Minute || timing.WeeklyMaxAge != 30*24*time.Hour {
		t.Fatalf("custom = %+v, %v", timing, err)
	}
	for _, bad := range []configuration{
		{SlotGraceMinutes: "0"}, {SlotGraceMinutes: "abc"}, {LeadTimeMinutes: "-1"}, {LeadTimeMinutes: "121"},
		{DailyInitialHours: "72"}, {WeeklyInitialDays: "20"},
	} {
		if _, err := parseDigestTiming(bad); err == nil {
			t.Errorf("%+v must be rejected", bad)
		}
	}
}
