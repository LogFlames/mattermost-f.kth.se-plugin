// Package emoji provides shared custom emoji checks for plugins.
package emoji

import (
	"fmt"
	"net/http"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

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
