// Package mentions provides shared detection of Mattermost global mentions.
package mentions

import (
	"regexp"
	"strings"
)

var (
	globalPattern    = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_.@/-])@(channel|all|here)(?:\.*(?:$|[^A-Za-z0-9_.-]))`)
	codeBlockPattern = regexp.MustCompile("(?s)```.*?(?:```|$)")
	inlinePattern    = regexp.MustCompile("`[^`\n]*`")
)

func withoutCode(message string) string {
	message = codeBlockPattern.ReplaceAllString(message, " ")
	return inlinePattern.ReplaceAllString(message, " ")
}

func HasGlobal(message string) bool {
	return strings.Contains(message, "@") && globalPattern.MatchString(withoutCode(message))
}

func Global(message string) []string {
	message = withoutCode(message)
	found := make(map[string]bool, 3)
	for {
		match := globalPattern.FindStringSubmatchIndex(message)
		if match == nil {
			break
		}
		found["@"+strings.ToLower(message[match[2]:match[3]])] = true
		message = message[match[3]:]
	}
	var result []string
	for _, mention := range []string{"@channel", "@all", "@here"} {
		if found[mention] {
			result = append(result, mention)
		}
	}
	return result
}
