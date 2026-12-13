package main

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

type fakeChannelReader struct{ channel *model.Channel }

func (r fakeChannelReader) GetChannel(string) (*model.Channel, *model.AppError) {
	return r.channel, nil
}

func TestPublicSourceRejectsNonPublicOrArchivedChannels(t *testing.T) {
	for _, test := range []struct {
		name    string
		channel *model.Channel
		valid   bool
	}{
		{"public", &model.Channel{Type: model.ChannelTypeOpen, TeamId: "team"}, true},
		{"private", &model.Channel{Type: model.ChannelTypePrivate, TeamId: "team"}, false},
		{"direct", &model.Channel{Type: model.ChannelTypeDirect}, false},
		{"group", &model.Channel{Type: model.ChannelTypeGroup}, false},
		{"archived", &model.Channel{Type: model.ChannelTypeOpen, TeamId: "team", DeleteAt: 1}, false},
		{"missing", nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := publicSource(fakeChannelReader{test.channel}, "channel")
			if (err == nil) != test.valid {
				t.Fatalf("publicSource error = %v, valid = %v", err, test.valid)
			}
		})
	}
}
