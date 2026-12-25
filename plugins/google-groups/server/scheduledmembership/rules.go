package scheduledmembership

import (
	"fmt"
	"strings"
	"time"
)

type Decision int

const (
	Apply Decision = iota
	Keep
	NeedsGoogleCreationTime
)

// Rules are ORed exemptions: a user matching any of them is kept.
type Rules struct {
	UserIDs               map[string]bool
	GroupMemberEmails     map[string]bool
	MattermostCreatedFrom time.Time
	GoogleCreatedFrom     time.Time
}

// AddDate adds a creation-date exemption; the earliest date of each kind wins.
func (r *Rules) AddDate(kind, date string, location *time.Location) error {
	from, err := DayStart(date, location)
	if err != nil {
		return err
	}
	var target *time.Time
	switch kind {
	case KindMattermostCreatedAt:
		target = &r.MattermostCreatedFrom
	case KindGoogleCreationTime:
		target = &r.GoogleCreatedFrom
	default:
		return fmt.Errorf("unknown date exemption %q", kind)
	}
	if target.IsZero() || from.Before(*target) {
		*target = from
	}
	return nil
}

// Decide checks a user against the rules. email is the user's organization
// address, or empty if the user has none.
func (r Rules) Decide(userID, email string, createdAt time.Time) Decision {
	if r.UserIDs[userID] {
		return Keep
	}
	if email != "" && r.GroupMemberEmails[strings.ToLower(email)] {
		return Keep
	}
	if !r.MattermostCreatedFrom.IsZero() && !createdAt.Before(r.MattermostCreatedFrom) {
		return Keep
	}
	if !r.GoogleCreatedFrom.IsZero() {
		return NeedsGoogleCreationTime
	}
	return Apply
}

// DecideGoogle completes a NeedsGoogleCreationTime decision.
func (r Rules) DecideGoogle(createdAt time.Time) Decision {
	if !createdAt.Before(r.GoogleCreatedFrom) {
		return Keep
	}
	return Apply
}
