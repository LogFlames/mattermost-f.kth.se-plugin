package scheduledmembership

import (
	"fmt"
	"time"
)

const (
	DefaultClock = "14:00"
	// LateRunGrace is how long after the scheduled time a change may still run.
	LateRunGrace = 24 * time.Hour
	// ApplyingLimit bounds retries of a change that started within the grace period.
	ApplyingLimit = 7 * 24 * time.Hour
	TimeZone      = "Europe/Stockholm"
)

const (
	StatePending   = "pending"
	StateNotifying = "notifying"
	StateNotified  = "notified"
	StateApplying  = "applying"

	PhaseNotify = "notify"
	PhaseApply  = "apply"

	ActionRemove = "remove"
	TargetTeam   = "team"
)

// Job is a scheduled membership change. Pages of candidate user IDs for the
// current phase are stored separately; PagesDone counts processed pages.
type Job struct {
	ID             string `json:"id"`
	Action         string `json:"action"`
	TargetType     string `json:"target_type"`
	TargetID       string `json:"target_id"`
	ChannelID      string `json:"channel_id"`
	CreatedBy      string `json:"created_by"`
	CreatedAt      int64  `json:"created_at"`
	Selector       string `json:"selector"`
	Targets        []Item `json:"targets,omitempty"`
	Exemptions     []Item `json:"exemptions,omitempty"`
	Date           string `json:"date,omitempty"`
	DM             bool   `json:"dm,omitempty"`
	ContactUserID  string `json:"contact_user_id,omitempty"`
	ContactGroupID string `json:"contact_group_id,omitempty"`
	ContactLabel   string `json:"contact_label,omitempty"`
	State          string `json:"state"`
	PageCount      int    `json:"page_count,omitempty"`
	PagesDone      int    `json:"pages_done,omitempty"`
	PageStarted    bool   `json:"page_started,omitempty"`
	Notified       int    `json:"notified,omitempty"`
	Applied        int    `json:"applied,omitempty"`
	Kept           int    `json:"kept,omitempty"`
	Unknown        int    `json:"unknown,omitempty"`
	Failed         int    `json:"failed,omitempty"`
	NoticesSkipped bool   `json:"notices_skipped,omitempty"`
	// MissingGroupsChecked records that admins were told about allowed
	// missing exempt groups one week before the warning time.
	MissingGroupsChecked bool `json:"missing_groups_checked,omitempty"`
	// MissingGroupsReported is set while admins have been told about a missing
	// exempt group, so that they are also told when it appears.
	MissingGroupsReported bool `json:"missing_groups_reported,omitempty"`
	// WarningRetryAt (Unix ms) is the single retry of warnings that were
	// postponed because an exempt group was missing; zero if not postponed.
	WarningRetryAt  int64  `json:"warning_retry_at,omitempty"`
	ProcessingError string `json:"processing_error,omitempty"`
}

type Step int

const (
	StepWait Step = iota
	StepNotify
	StepApply
	StepExpire
)

// ParseClock parses a configured HH:MM time.
func ParseClock(value string) (int, int, error) {
	clock, err := time.Parse("15:04", value)
	if err != nil || clock.Format("15:04") != value {
		return 0, 0, fmt.Errorf("specify the time as HH:MM, for example 14:00")
	}
	return clock.Hour(), clock.Minute(), nil
}

// DayStart returns midnight at the start of date in location.
func DayStart(date string, location *time.Location) (time.Time, error) {
	if err := ValidateDate(date); err != nil {
		return time.Time{}, err
	}
	return time.ParseInLocation(dateLayout, date, location)
}

// ScheduledTime combines a date and an HH:MM clock in location.
func ScheduledTime(date, clock string, location *time.Location) (time.Time, error) {
	day, err := DayStart(date, location)
	if err != nil {
		return time.Time{}, err
	}
	hour, minute, err := ParseClock(clock)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, location), nil
}

// NoticeTime is one week before the change at the same local time.
func NoticeTime(applyAt time.Time, location *time.Location) time.Time {
	return applyAt.In(location).AddDate(0, 0, -7)
}

// MissingGroupCheckTime is one week before the notice time, early enough for
// admins to create a missing group before warnings are due.
func MissingGroupCheckTime(applyAt time.Time, location *time.Location) time.Time {
	return NoticeTime(NoticeTime(applyAt, location), location)
}

// Next decides what a job should do now, or when it should next be checked.
// Notices never delay the change: once it is due, remaining notices are skipped.
// A change that has not started within LateRunGrace expires; one that has
// started may finish until ApplyingLimit.
func Next(state string, dm bool, applyAt, now time.Time, location *time.Location) (Step, time.Time) {
	limit := LateRunGrace
	if state == StateApplying {
		limit = ApplyingLimit
	}
	if !now.Before(applyAt.Add(limit)) {
		return StepExpire, now
	}
	if state == StateApplying || !now.Before(applyAt) {
		return StepApply, now
	}
	if dm && state != StateNotified {
		noticeAt := NoticeTime(applyAt, location)
		if !now.Before(noticeAt) {
			return StepNotify, now
		}
		return StepWait, noticeAt
	}
	return StepWait, applyAt
}
