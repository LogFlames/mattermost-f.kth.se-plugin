package main

import (
	"context"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

func TestThreadEmojiProvisioningDisabled(t *testing.T) {
	api := &threadConfigTestAPI{emojiErr: model.NewAppError("lookup", "failed", nil, "", 500)}
	p := &Plugin{configuration: &configuration{}}
	p.SetAPI(api)
	if err := p.provisionThreadEmojisIfEnabled(context.Background()); err != nil || api.emoji != "" {
		t.Fatalf("disabled feature performed emoji work: %v", err)
	}
}
