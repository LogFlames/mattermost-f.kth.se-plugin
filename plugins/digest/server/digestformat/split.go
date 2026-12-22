package digestformat

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func Split(message string, maxRunes int) ([]string, error) {
	if message == "" {
		return nil, nil
	}
	var result []string
	var current, title, section, subsection, emittedSection, emittedSubsection string
	for _, line := range strings.Split(message, "\n") {
		switch {
		case strings.HasPrefix(line, "### "):
			title = line
		case strings.HasPrefix(line, "#### "):
			section, subsection = line, ""
		case strings.HasPrefix(line, "##### "):
			subsection = line
		case line == "":
			continue
		case strings.HasPrefix(line, "*") && strings.HasSuffix(line, "*") && title != "" && section == "" && !strings.Contains(title, "\n"):
			title += "\n" + line
		case strings.HasPrefix(line, "- "):
			if title == "" || section == "" {
				return nil, fmt.Errorf("digest item has no heading")
			}
			heading := section
			if subsection != "" {
				heading += "\n\n" + subsection
			}
			sectionChanged := section != emittedSection
			// Each section heading is emitted once; follow-up posts only repeat it when a new section starts.
			var lead string
			switch {
			case sectionChanged:
				lead = "\n\n" + heading
			case subsection != emittedSubsection:
				lead = "\n\n" + subsection
			}
			emittedSection, emittedSubsection = section, subsection
			if current == "" {
				if len(result) == 0 {
					current = title
					lead = "\n\n" + heading
				} else {
					lead = ""
					if subsection != "" {
						lead = subsection
					}
				}
			}
			if utf8.RuneCountInString(current+lead+"\n"+line) > maxRunes && strings.Contains(current, "\n- ") {
				result = append(result, current)
				current = ""
				lead = ""
				if subsection != "" {
					lead = subsection
				}
			}
			current += lead
			if utf8.RuneCountInString(current+"\n"+line) > maxRunes {
				return nil, fmt.Errorf("a digest item exceeds the Mattermost post size limit")
			}
			current += "\n" + line
		default:
			return nil, fmt.Errorf("unexpected digest output format")
		}
	}
	if strings.TrimSpace(current) != "" {
		result = append(result, strings.TrimSpace(current))
	}
	return result, nil
}
