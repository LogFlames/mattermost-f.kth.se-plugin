// Package scheduledmembership holds the command-independent parts of
// scheduled membership changes: option parsing, scheduling, exemption rules,
// and notification texts.
package scheduledmembership

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

const (
	SelectorAll = "@all"
	// SelectorUsers selects the job's Targets, resolved Mattermost user IDs.
	SelectorUsers = "@users"

	KindGroup               = "g"
	KindUser                = "u"
	KindMattermostCreatedAt = "mm_createat_after"
	KindGoogleCreationTime  = "g_creationtime_after"

	dateLayout = "2006-01-02"
)

// Item is one exemption. Value is a group address, a user ID, or a date once
// resolved; Label keeps a readable name for user IDs.
type Item struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
	// AllowMissing lets a group exemption refer to a Google Group that does
	// not exist yet; the job then waits for the group instead of failing.
	AllowMissing bool `json:"allow_missing,omitempty"`
}

func (i Item) String() string {
	value := i.Value
	if i.Label != "" {
		value = i.Label
	}
	return i.Kind + ":" + value
}

func groupLocalPart(value string) string {
	local, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(value)), "@")
	return local
}

type Options struct {
	Except  []Item
	Date    string
	DM      bool
	Contact string
}

// ParseOptions parses a block such as
// {except:[g:group,u:name,mm_createat_after:2026-08-01],at:2027-10-01,dm:true,contact:@user}.
func ParseOptions(input string) (Options, error) {
	var options Options
	input = strings.TrimSpace(input)
	if len(input) < 2 || !strings.HasPrefix(input, "{") || !strings.HasSuffix(input, "}") {
		return options, fmt.Errorf("wrap the options in braces, for example `{at:2027-10-01,dm:true}`")
	}
	inner := strings.TrimSpace(input[1 : len(input)-1])
	if inner == "" {
		return options, nil
	}
	entries, err := splitTopLevel(inner)
	if err != nil {
		return options, err
	}
	seen := make(map[string]bool, len(entries))
	var allowMissing []string
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, ":")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || key == "" || value == "" {
			return options, fmt.Errorf("option %q must have the form key:value", strings.TrimSpace(entry))
		}
		if seen[key] {
			return options, fmt.Errorf("option %q is given more than once", key)
		}
		seen[key] = true
		switch key {
		case "except":
			if !strings.HasPrefix(value, "[") || !strings.HasSuffix(value, "]") {
				return options, fmt.Errorf("`except` must be a list such as `[g:group,u:username]`")
			}
			if options.Except, err = parseExcept(value[1 : len(value)-1]); err != nil {
				return options, err
			}
		case "allow_missing":
			if !strings.HasPrefix(value, "[") || !strings.HasSuffix(value, "]") {
				return options, fmt.Errorf("`allow_missing` must be a list such as `[group1,group2]`")
			}
			if allowMissing, err = parseAllowMissing(value[1 : len(value)-1]); err != nil {
				return options, err
			}
		case "at":
			if err := ValidateDate(value); err != nil {
				return options, fmt.Errorf("`at`: %w", err)
			}
			options.Date = value
		case "dm":
			if options.DM, err = parseDM(value); err != nil {
				return options, err
			}
		case "contact":
			if err := validateContact(value); err != nil {
				return options, err
			}
			options.Contact = value
		default:
			return options, fmt.Errorf("unknown option %q; use except, allow_missing, at, dm, or contact", key)
		}
	}
	return options, finishOptions(&options, allowMissing)
}

// NewOptions validates options given as separate values, with the same rules
// as ParseOptions. except and allowMissing are comma-separated lists without
// brackets; empty values are omitted options.
func NewOptions(except, allowMissing, date, dm, contact string) (Options, error) {
	var options Options
	var names []string
	var err error
	if strings.TrimSpace(except) != "" {
		if options.Except, err = parseExcept(except); err != nil {
			return options, err
		}
	}
	if strings.TrimSpace(allowMissing) != "" {
		if names, err = parseAllowMissing(allowMissing); err != nil {
			return options, err
		}
	}
	if date = strings.TrimSpace(date); date != "" {
		if err := ValidateDate(date); err != nil {
			return options, fmt.Errorf("`at`: %w", err)
		}
		options.Date = date
	}
	if dm = strings.TrimSpace(dm); dm != "" {
		if options.DM, err = parseDM(dm); err != nil {
			return options, err
		}
	}
	if contact = strings.TrimSpace(contact); contact != "" {
		if err := validateContact(contact); err != nil {
			return options, err
		}
		options.Contact = contact
	}
	return options, finishOptions(&options, names)
}

func parseExcept(list string) ([]Item, error) {
	list = strings.TrimSpace(list)
	if list == "" {
		return nil, nil
	}
	items, err := ParseItems(strings.Split(list, ","))
	if err != nil {
		return nil, err
	}
	return AppendUnique(nil, items...), nil
}

func parseAllowMissing(list string) ([]string, error) {
	var names []string
	for _, name := range strings.Split(strings.TrimSpace(list), ",") {
		name = strings.TrimSpace(name)
		if name == "" || strings.IndexFunc(name, invalidNameRune) >= 0 || strings.Contains(name, ":") {
			return nil, fmt.Errorf("`allow_missing` must list group names such as `[group1,group2]`")
		}
		names = append(names, name)
	}
	return names, nil
}

func parseDM(value string) (bool, error) {
	switch value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("`dm` must be true or false")
}

func validateContact(value string) error {
	name := strings.TrimPrefix(value, "@")
	if !strings.HasPrefix(value, "@") || name == "" || strings.IndexFunc(name, invalidNameRune) >= 0 {
		return fmt.Errorf("`contact` must be a Mattermost @user or @usergroup")
	}
	return nil
}

// finishOptions marks allowed missing groups and checks option combinations.
func finishOptions(options *Options, allowMissing []string) error {
	for _, name := range allowMissing {
		found := false
		for index, item := range options.Except {
			if item.Kind == KindGroup && groupLocalPart(item.Value) == groupLocalPart(name) {
				options.Except[index].AllowMissing = true
				found = true
			}
		}
		if !found {
			return fmt.Errorf("`allow_missing` group %q must also be listed as `g:%s` in `except`", name, name)
		}
	}
	if options.Contact != "" && !options.DM {
		return fmt.Errorf("`contact` requires `dm:true`")
	}
	return nil
}

func splitTopLevel(input string) ([]string, error) {
	var entries []string
	depth, start := 0, 0
	for index, r := range input {
		switch r {
		case '[':
			depth++
			if depth > 1 {
				return nil, fmt.Errorf("lists cannot be nested")
			}
		case ']':
			depth--
			if depth < 0 {
				return nil, fmt.Errorf("unbalanced `]` in options")
			}
		case '{', '}':
			return nil, fmt.Errorf("unexpected %q in options", r)
		case ',':
			if depth == 0 {
				entries = append(entries, input[start:index])
				start = index + 1
			}
		}
	}
	if depth != 0 {
		return nil, fmt.Errorf("unbalanced `[` in options")
	}
	return append(entries, input[start:]), nil
}

// ParseItems parses exemptions such as g:group, u:@name, or mm_createat_after:2026-08-01.
func ParseItems(parts []string) ([]Item, error) {
	items := make([]Item, 0, len(parts))
	for _, part := range parts {
		item, err := ParseItem(part)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// SplitItems splits exemption arguments separated by commas or whitespace.
func SplitItems(input string) []string {
	return strings.FieldsFunc(input, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

func ParseItem(input string) (Item, error) {
	input = strings.TrimSpace(input)
	kind, value, ok := strings.Cut(input, ":")
	value = strings.TrimSpace(value)
	if !ok || value == "" {
		return Item{}, fmt.Errorf("exemption %q must be one of `g:GROUP`, `u:USERNAME`, `mm_createat_after:YYYY-MM-DD`, or `g_creationtime_after:YYYY-MM-DD`", input)
	}
	if strings.IndexFunc(value, invalidNameRune) >= 0 {
		return Item{}, fmt.Errorf("exemption %q contains invalid characters", input)
	}
	switch kind {
	case KindGroup:
	case KindUser:
		value = strings.TrimPrefix(value, "@")
		if value == "" {
			return Item{}, fmt.Errorf("exemption %q has no username", input)
		}
	case KindMattermostCreatedAt, KindGoogleCreationTime:
		if err := ValidateDate(value); err != nil {
			return Item{}, fmt.Errorf("exemption %q: %w", input, err)
		}
	default:
		return Item{}, fmt.Errorf("unknown exemption type %q; use g:, u:, mm_createat_after:, or g_creationtime_after:", kind)
	}
	return Item{Kind: kind, Value: value}, nil
}

// ParseUsernames parses @user1,@user2 lists separated by commas or whitespace,
// returning lower-case usernames without duplicates.
func ParseUsernames(input string) ([]string, error) {
	parts := SplitItems(input)
	if len(parts) == 0 {
		return nil, fmt.Errorf("list at least one user as `@USERNAME`")
	}
	seen := make(map[string]bool, len(parts))
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		name := strings.ToLower(strings.TrimPrefix(part, "@"))
		if !strings.HasPrefix(part, "@") || name == "" || strings.IndexFunc(name, invalidNameRune) >= 0 {
			return nil, fmt.Errorf("%q is not a user; list users as `@USERNAME`", part)
		}
		if "@"+name == SelectorAll {
			return nil, fmt.Errorf("`%s` cannot be combined with listed users", SelectorAll)
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names, nil
}

// AppendUnique appends items that are not already present (case-insensitively).
func AppendUnique(existing []Item, items ...Item) []Item {
	seen := make(map[string]bool, len(existing)+len(items))
	for _, item := range existing {
		seen[item.Kind+":"+strings.ToLower(item.Value)] = true
	}
	for _, item := range items {
		key := item.Kind + ":" + strings.ToLower(item.Value)
		if !seen[key] {
			seen[key] = true
			existing = append(existing, item)
		}
	}
	return existing
}

func ValidateDate(value string) error {
	date, err := time.Parse(dateLayout, value)
	if err != nil || date.Format(dateLayout) != value {
		return fmt.Errorf("specify the date as YYYY-MM-DD")
	}
	return nil
}

func invalidNameRune(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune(",[]{}`", r)
}
