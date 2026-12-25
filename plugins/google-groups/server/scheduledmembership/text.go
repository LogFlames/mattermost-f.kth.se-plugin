package scheduledmembership

import (
	"fmt"
	"strings"
)

// ValidateDMText checks a custom DM text against its required placeholders;
// an empty text uses the default.
func ValidateDMText(text string, required ...string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	for _, placeholder := range required {
		if !strings.Contains(text, placeholder) {
			return fmt.Errorf("must contain %s", strings.Join(required, ", "))
		}
	}
	return nil
}

// RenderDM replaces {{name}} placeholders, falling back to defaultText.
func RenderDM(text, defaultText string, values map[string]string) string {
	if strings.TrimSpace(text) == "" {
		text = defaultText
	}
	pairs := make([]string, 0, 2*len(values))
	for name, value := range values {
		pairs = append(pairs, "{{"+name+"}}", value)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
