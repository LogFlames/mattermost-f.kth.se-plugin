package main

import (
	"fmt"

	"github.com/mattermost/mattermost/server/public/model"
)

type channelReader interface {
	GetChannel(channelID string) (*model.Channel, *model.AppError)
}

func publicSource(api channelReader, channelID string) (*model.Channel, error) {
	channel, appErr := api.GetChannel(channelID)
	if appErr != nil {
		return nil, fmt.Errorf("load source channel %s: %w", channelID, appErr)
	}
	if channel == nil || channel.Type != model.ChannelTypeOpen || channel.DeleteAt != 0 || channel.TeamId == "" {
		return nil, fmt.Errorf("source channel %s must be an active public team channel", channelID)
	}
	return channel, nil
}
