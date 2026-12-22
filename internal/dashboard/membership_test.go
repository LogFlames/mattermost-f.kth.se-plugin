package dashboard

import (
	"context"
	"net/http"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type missingMembersAPI struct {
	plugin.API
	lookups int
}

func (*missingMembersAPI) GetUsersInTeam(string, int, int) ([]*model.User, *model.AppError) {
	return []*model.User{{Id: "user"}}, nil
}

func (a *missingMembersAPI) GetChannelMember(string, string) (*model.ChannelMember, *model.AppError) {
	a.lookups++
	return nil, Error(http.StatusNotFound, "not a member")
}

func TestAddMissingMembersStopsAtPreviewLimit(t *testing.T) {
	api := &missingMembersAPI{}
	preview := &Preview{Changes: make([]Change, MaxChanges-1)}
	channels := []*model.Channel{{Id: "first"}, {Id: "second"}, {Id: "third"}}
	err := AddMissingMembers(context.Background(), api, preview, "team", channels, nil)
	if err == nil || err.StatusCode != http.StatusBadRequest || api.lookups != 2 || len(preview.Changes) != MaxChanges {
		t.Fatalf("error=%v, lookups=%d, changes=%d", err, api.lookups, len(preview.Changes))
	}
}
