// Package emoji provides shared custom emoji operations for plugins.
package emoji

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

// ParseName parses an emoji name written as :name:.
func ParseName(value string) (string, error) {
	if len(value) < 3 || value[0] != ':' || value[len(value)-1] != ':' ||
		strings.ContainsFunc(value[1:len(value)-1], unicode.IsSpace) || strings.Contains(value[1:len(value)-1], ":") {
		return "", fmt.Errorf("emoji names must use :name: format without whitespace")
	}
	return value[1 : len(value)-1], nil
}

// Require checks that a custom emoji has been created.
func Require(api plugin.API, name string) error {
	if err := model.IsValidEmojiName(name); err != nil {
		return fmt.Errorf("invalid emoji name: %w", err)
	}
	existing, err := api.GetEmojiByName(name)
	if err != nil {
		if err.StatusCode == http.StatusNotFound {
			return fmt.Errorf("custom emoji :%s: is missing; create it in Mattermost", name)
		}
		return fmt.Errorf("look up custom emoji :%s:: %w", name, err)
	}
	if existing == nil {
		return fmt.Errorf("custom emoji :%s: lookup returned no emoji", name)
	}
	return nil
}
