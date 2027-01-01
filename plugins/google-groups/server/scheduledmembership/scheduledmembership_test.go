package scheduledmembership

import (
	"strings"
	"testing"
	"time"
)

func stockholm(t *testing.T) *time.Location {
	t.Helper()
	location, err := time.LoadLocation(TimeZone)
	if err != nil {
		t.Fatal(err)
	}
	return location
}

func TestParseOptions(t *testing.T) {
	options, err := ParseOptions("{except:[g:year-27, u:@Alice, mm_createat_after:2026-08-01, u:alice],at:2027-10-01,dm:true,contact:@helpdesk}")
	if err != nil {
		t.Fatal(err)
	}
	if options.Date != "2027-10-01" || !options.DM || options.Contact != "@helpdesk" {
		t.Fatalf("unexpected options: %+v", options)
	}
	want := []Item{{Kind: KindGroup, Value: "year-27"}, {Kind: KindUser, Value: "Alice"}, {Kind: KindMattermostCreatedAt, Value: "2026-08-01"}}
	if len(options.Except) != len(want) {
		t.Fatalf("exemptions = %+v, want %+v", options.Except, want)
	}
	for i := range want {
		if options.Except[i] != want[i] {
			t.Fatalf("exemptions = %+v, want %+v", options.Except, want)
		}
	}
	if options, err := ParseOptions("{dm:true}"); err != nil || !options.DM || options.Date != "" {
		t.Fatalf("DM without date should be allowed: %+v, %v", options, err)
	}

	for input, wantErr := range map[string]string{
		"at:2027-10-01":                     "braces",
		"{at:2027-10-01,at:2027-10-02}":     "more than once",
		"{at:2027-02-30}":                   "YYYY-MM-DD",
		"{when:2027-10-01}":                 "unknown option",
		"{contact:@helpdesk}":               "requires `dm:true`",
		"{dm:true,contact:helpdesk}":        "@user",
		"{dm:yes}":                          "true or false",
		"{except:g:group}":                  "must be a list",
		"{except:[x:value]}":                "unknown exemption type",
		"{except:[mm_createat_after:soon]}": "YYYY-MM-DD",
		"{except:[[g:group]]}":              "",
	} {
		if _, err := ParseOptions(input); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("ParseOptions(%q) error = %v, want %q", input, err, wantErr)
		}
	}
}

func TestParseOptionsAllowMissing(t *testing.T) {
	options, err := ParseOptions("{allow_missing:[year-28@example.org],except:[g:year-28,g:board]}")
	if err != nil {
		t.Fatal(err)
	}
	want := []Item{{Kind: KindGroup, Value: "year-28", AllowMissing: true}, {Kind: KindGroup, Value: "board"}}
	if len(options.Except) != 2 || options.Except[0] != want[0] || options.Except[1] != want[1] {
		t.Fatalf("exemptions = %+v, want %+v", options.Except, want)
	}
	for _, input := range []string{"{allow_missing:[year-28]}", "{allow_missing:[board],except:[u:board]}", "{allow_missing:board,except:[g:board]}"} {
		if _, err := ParseOptions(input); err == nil {
			t.Errorf("ParseOptions(%q) succeeded", input)
		}
	}
}

func TestNewOptions(t *testing.T) {
	options, err := NewOptions("g:year-28, u:@Alice", "year-28", "2027-10-01", "true", "@helpdesk")
	if err != nil {
		t.Fatal(err)
	}
	want := []Item{{Kind: KindGroup, Value: "year-28", AllowMissing: true}, {Kind: KindUser, Value: "Alice"}}
	if options.Date != "2027-10-01" || !options.DM || options.Contact != "@helpdesk" || len(options.Except) != 2 ||
		options.Except[0] != want[0] || options.Except[1] != want[1] {
		t.Fatalf("options = %+v", options)
	}
	if options, err := NewOptions("", "", "", "", ""); err != nil || options.DM || options.Date != "" || len(options.Except) != 0 {
		t.Fatalf("empty options = %+v, %v", options, err)
	}
	for _, args := range [][5]string{
		{"", "", "", "false", "@helpdesk"},
		{"", "year-28", "", "", ""},
		{"", "", "2027-02-30", "", ""},
		{"x:value", "", "", "", ""},
		{"", "", "", "yes", ""},
	} {
		if _, err := NewOptions(args[0], args[1], args[2], args[3], args[4]); err == nil {
			t.Errorf("NewOptions%q succeeded", args)
		}
	}
}

func TestParseUsernames(t *testing.T) {
	names, err := ParseUsernames("@Alice, @bob  @alice,@carol.d @users")
	if err != nil || strings.Join(names, " ") != "alice bob carol.d users" {
		t.Fatalf("ParseUsernames = %v, %v", names, err)
	}
	for input, wantErr := range map[string]string{
		"":            "at least one",
		"@alice,bob":  "not a user",
		"@":           "not a user",
		"@alice,@all": "cannot be combined",
	} {
		if _, err := ParseUsernames(input); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("ParseUsernames(%q) error = %v, want %q", input, err, wantErr)
		}
	}
}

func TestAppendUniqueKeepsExistingItems(t *testing.T) {
	existing := []Item{{Kind: KindUser, Value: "id1", Label: "@alice"}}
	items, err := ParseItems(SplitItems("u:ID1, g:board  g:Board"))
	if err != nil {
		t.Fatal(err)
	}
	got := AppendUnique(existing, items...)
	if len(got) != 2 || got[0].Label != "@alice" || got[1] != (Item{Kind: KindGroup, Value: "board"}) {
		t.Fatalf("AppendUnique = %+v", got)
	}
}

func TestScheduledTimeUsesStockholmClockAcrossDST(t *testing.T) {
	location := stockholm(t)
	applyAt, err := ScheduledTime("2027-04-01", "14:00", location)
	if err != nil {
		t.Fatal(err)
	}
	if got := applyAt.UTC(); !got.Equal(time.Date(2027, 4, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("apply time = %s", got)
	}
	// The notice is a week earlier at the same local time, before the DST change.
	if got := NoticeTime(applyAt, location).UTC(); !got.Equal(time.Date(2027, 3, 25, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("notice time = %s", got)
	}
	for _, clock := range []string{"24:00", "14", "1400", "14:60"} {
		if _, err := ScheduledTime("2027-04-01", clock, location); err == nil {
			t.Errorf("clock %q should be rejected", clock)
		}
	}
}

func TestNext(t *testing.T) {
	location := stockholm(t)
	applyAt := time.Date(2027, 10, 1, 14, 0, 0, 0, location)
	noticeAt := NoticeTime(applyAt, location)
	for _, test := range []struct {
		name  string
		state string
		dm    bool
		now   time.Time
		step  Step
		at    time.Time
	}{
		{"waits for the notice", StatePending, true, noticeAt.Add(-time.Hour), StepWait, noticeAt},
		{"waits for removal without DMs", StatePending, false, noticeAt.Add(time.Hour), StepWait, applyAt},
		{"notifies a week before", StatePending, true, noticeAt, StepNotify, noticeAt},
		{"continues notifying", StateNotifying, true, applyAt.Add(-time.Minute), StepNotify, applyAt.Add(-time.Minute)},
		{"waits after notifying", StateNotified, true, noticeAt.Add(time.Hour), StepWait, applyAt},
		{"skips unsent notices once due", StatePending, true, applyAt, StepApply, applyAt},
		{"skips unfinished notices once due", StateNotifying, true, applyAt.Add(time.Hour), StepApply, applyAt.Add(time.Hour)},
		{"runs late within the grace period", StateNotified, true, applyAt.Add(LateRunGrace - time.Second), StepApply, applyAt.Add(LateRunGrace - time.Second)},
		{"expires after the grace period", StatePending, false, applyAt.Add(LateRunGrace), StepExpire, applyAt.Add(LateRunGrace)},
		{"finishes a started removal after the grace period", StateApplying, false, applyAt.Add(2 * LateRunGrace), StepApply, applyAt.Add(2 * LateRunGrace)},
		{"expires a stalled removal", StateApplying, false, applyAt.Add(ApplyingLimit), StepExpire, applyAt.Add(ApplyingLimit)},
	} {
		step, at := Next(test.state, test.dm, applyAt, test.now, location)
		if step != test.step || !at.Equal(test.at) {
			t.Errorf("%s: Next = %v at %s, want %v at %s", test.name, step, at, test.step, test.at)
		}
	}
}

func TestRulesDecide(t *testing.T) {
	location := stockholm(t)
	rules := Rules{UserIDs: map[string]bool{"kept": true}, GroupMemberEmails: map[string]bool{"member@example.org": true}}
	for _, date := range []string{"2026-09-01", "2026-08-01"} {
		if err := rules.AddDate(KindMattermostCreatedAt, date, location); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, location)
	old := start.Add(-time.Second)
	for _, test := range []struct {
		userID, email string
		created       time.Time
		want          Decision
	}{
		{"kept", "", old, Keep},
		{"other", "Member@example.org", old, Keep},
		{"other", "", start, Keep},
		{"other", "other@example.org", old, Apply},
	} {
		if got := rules.Decide(test.userID, test.email, test.created); got != test.want {
			t.Errorf("Decide(%q, %q, %s) = %v, want %v", test.userID, test.email, test.created, got, test.want)
		}
	}

	if err := rules.AddDate(KindGoogleCreationTime, "2026-08-01", location); err != nil {
		t.Fatal(err)
	}
	if got := rules.Decide("other", "other@example.org", old); got != NeedsGoogleCreationTime {
		t.Fatalf("Decide = %v, want NeedsGoogleCreationTime", got)
	}
	if rules.DecideGoogle(start) != Keep || rules.DecideGoogle(old) != Apply {
		t.Fatal("DecideGoogle did not compare against the Stockholm day start")
	}
}

func TestDMText(t *testing.T) {
	if err := ValidateDMText("Leaving {{team}}", "{{team}}", "{{contact}}"); err == nil {
		t.Fatal("missing placeholder should be rejected")
	}
	if err := ValidateDMText("", "{{team}}"); err != nil {
		t.Fatalf("empty text uses the default: %v", err)
	}
	got := RenderDM(" ", "Removed from {{team}}; ask {{contact}}.", map[string]string{"team": "[Year](url)", "contact": "@helpdesk"})
	if got != "Removed from [Year](url); ask @helpdesk." {
		t.Fatalf("RenderDM = %q", got)
	}
}
