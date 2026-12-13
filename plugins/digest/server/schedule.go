package main

import (
	"fmt"
	"strings"
	"time"
)

const (
	defaultDailyDigestTime   = "17:23"
	defaultWeeklyDigestTime  = "12:15"
	defaultWeeklyDigestDay   = "monday"
	digestGenerationLeadTime = 5 * time.Minute
)

func parseDigestTime(value, defaultValue string) (int, int, error) {
	if strings.TrimSpace(value) == "" {
		value = defaultValue
	}
	if len(value) != 5 || value[2] != ':' {
		return 0, 0, fmt.Errorf("expected 24-hour HH:MM")
	}
	parsed, err := time.Parse("15:04", value)
	if err != nil {
		return 0, 0, fmt.Errorf("expected 24-hour HH:MM")
	}
	return parsed.Hour(), parsed.Minute(), nil
}

func parseDigestWeekday(value string) (time.Weekday, error) {
	if strings.TrimSpace(value) == "" {
		value = defaultWeeklyDigestDay
	}
	switch value {
	case "sunday":
		return time.Sunday, nil
	case "monday":
		return time.Monday, nil
	case "tuesday":
		return time.Tuesday, nil
	case "wednesday":
		return time.Wednesday, nil
	case "thursday":
		return time.Thursday, nil
	case "friday":
		return time.Friday, nil
	case "saturday":
		return time.Saturday, nil
	default:
		return 0, fmt.Errorf("expected a weekday")
	}
}

func latestDigestSlot(cadence, dailyTime, weeklyDay, weeklyTime string, now time.Time, location *time.Location) (time.Time, error) {
	if location == nil {
		return time.Time{}, fmt.Errorf("digest timezone is required")
	}
	local := now.In(location)
	year, month, day := local.Date()
	switch cadence {
	case "daily":
		hour, minute, err := parseDigestTime(dailyTime, defaultDailyDigestTime)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid daily digest time: %w", err)
		}
		slot := time.Date(year, month, day, hour, minute, 0, 0, location)
		if local.Before(slot) {
			slot = slot.AddDate(0, 0, -1)
		}
		return slot, nil
	case "weekly":
		hour, minute, err := parseDigestTime(weeklyTime, defaultWeeklyDigestTime)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid weekly digest time: %w", err)
		}
		weekday, err := parseDigestWeekday(weeklyDay)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid weekly digest day: %w", err)
		}
		daysSinceSlot := (int(local.Weekday()) - int(weekday) + 7) % 7
		slot := time.Date(year, month, day, hour, minute, 0, 0, location).AddDate(0, 0, -daysSinceSlot)
		if local.Before(slot) {
			slot = slot.AddDate(0, 0, -7)
		}
		return slot, nil
	default:
		return time.Time{}, fmt.Errorf("unknown digest cadence %q", cadence)
	}
}
