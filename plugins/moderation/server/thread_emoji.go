package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/emoji"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/plugins/moderation/assets"
)

func (p *Plugin) runThreadEmojiWorker(ctx context.Context) {
	var lastError string
	for {
		if _, ok := worker.Wait(ctx, nil, 10*time.Second); !ok {
			return
		}
		err := p.provisionThreadEmojisIfEnabled(ctx)
		if err == nil {
			lastError = ""
		} else if ctx.Err() == nil && err.Error() != lastError {
			message := "Could not provision thread-locking emoji; check the moderation bot's emoji permissions and Mattermost connection"
			var creationErr *emoji.CreationError
			if errors.As(err, &creationErr) {
				message = fmt.Sprintf("Could not provision :%s: emoji; check the moderation bot's emoji permissions and Mattermost connection", creationErr.Name)
				if creationErr.StatusCode != 0 {
					message += fmt.Sprintf(" (HTTP %d)", creationErr.StatusCode)
				}
			}
			p.reportError(message, "error", err)
			lastError = err.Error()
		}
	}
}

func (p *Plugin) provisionThreadEmojisIfEnabled(ctx context.Context) error {
	p.configurationUpdateLock.Lock()
	defer p.configurationUpdateLock.Unlock()
	if !p.getConfiguration().ThreadLockingEnabled {
		return nil
	}
	return emoji.Ensure(ctx, p.API, p.pluginBot.UserId, []emoji.Definition{
		{Name: threadLockedEmoji, Image: assets.ThreadLockedImage, Filename: "thread-locked.png"},
		{Name: threadMentionLockedEmoji, Image: assets.ThreadLockedImage, Filename: "thread-locked.png"},
	})
}
