package emoji

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type emojiTestAPI struct {
	plugin.API
	emoji *model.Emoji
	err   *model.AppError
}

func (a *emojiTestAPI) GetEmojiByName(string) (*model.Emoji, *model.AppError) {
	return a.emoji, a.err
}

func TestRequire(t *testing.T) {
	lookupErr := model.NewAppError("lookup", "failed", nil, "", http.StatusInternalServerError)
	for _, tc := range []struct {
		name    string
		api     emojiTestAPI
		wantErr string
	}{
		{name: "present", api: emojiTestAPI{emoji: &model.Emoji{Name: "example"}}},
		{name: "missing", api: emojiTestAPI{err: model.NewAppError("lookup", "missing", nil, "", http.StatusNotFound)}, wantErr: "create it in Mattermost"},
		{name: "lookup failed", api: emojiTestAPI{err: lookupErr}, wantErr: "look up custom emoji"},
		{name: "empty result", wantErr: "returned no emoji"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Require(&tc.api, "example")
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			if tc.name == "lookup failed" && !errors.Is(err, lookupErr) {
				t.Fatalf("lookup error was not preserved: %v", err)
			}
		})
	}
}
