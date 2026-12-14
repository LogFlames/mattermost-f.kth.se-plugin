package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMaxPromptBytes   = 40000
	defaultDailyDigestTime  = "17:23"
	defaultWeeklyDigestTime = "12:15"
	defaultWeeklyDigestDay  = "monday"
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

func parseBoundedInt(value string, defaultValue, minValue, maxValue int) (int, error) {
	if strings.TrimSpace(value) == "" {
		return defaultValue, nil
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || parsed < minValue || parsed > maxValue {
		return 0, fmt.Errorf("expected a whole number between %d and %d", minValue, maxValue)
	}
	return parsed, nil
}

// digestTiming holds the configurable scheduling limits. Empty settings use defaults.
type digestTiming struct {
	Lead, Grace                 time.Duration
	DailyInitial, DailyMaxAge   time.Duration
	WeeklyInitial, WeeklyMaxAge time.Duration
}

func parseDigestTiming(config configuration) (digestTiming, error) {
	var timing digestTiming
	for _, field := range []struct {
		name          string
		value         string
		def, min, max int
		unit          time.Duration
		target        *time.Duration
	}{
		{"generation lead time", config.LeadTimeMinutes, 5, 0, 120, time.Minute, &timing.Lead},
		{"missed slot grace period", config.SlotGraceMinutes, 60, 1, 24 * 60, time.Minute, &timing.Grace},
		{"daily initial look-back", config.DailyInitialHours, 24, 1, 24 * 14, time.Hour, &timing.DailyInitial},
		{"daily maximum catch-up", config.DailyMaxAgeHours, 48, 1, 24 * 14, time.Hour, &timing.DailyMaxAge},
		{"weekly initial look-back", config.WeeklyInitialDays, 7, 1, 90, 24 * time.Hour, &timing.WeeklyInitial},
		{"weekly maximum catch-up", config.WeeklyMaxAgeDays, 14, 1, 90, 24 * time.Hour, &timing.WeeklyMaxAge},
	} {
		value, err := parseBoundedInt(field.value, field.def, field.min, field.max)
		if err != nil {
			return digestTiming{}, fmt.Errorf("invalid %s: %w", field.name, err)
		}
		*field.target = time.Duration(value) * field.unit
	}
	if timing.DailyInitial > timing.DailyMaxAge || timing.WeeklyInitial > timing.WeeklyMaxAge {
		return digestTiming{}, fmt.Errorf("initial look-back may not exceed the maximum catch-up age")
	}
	return timing, nil
}

func (t digestTiming) window(cadence string) (initial, maxAge time.Duration) {
	if cadence == "weekly" {
		return t.WeeklyInitial, t.WeeklyMaxAge
	}
	return t.DailyInitial, t.DailyMaxAge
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
