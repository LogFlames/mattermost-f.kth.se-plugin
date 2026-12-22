package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type massAddDisconnectedAPI struct{ plugin.API }

func (*massAddDisconnectedAPI) GetChannel(string) (*model.Channel, *model.AppError) {
	// Match the RPC client's zero-value returns after a transport failure.
	return nil, nil
}

func TestMassAddDisconnectedAPI(t *testing.T) {
	p := &Plugin{configuration: &configuration{MassAddEnabled: true}}
	p.SetAPI(&massAddDisconnectedAPI{})
	response, err := p.ExecuteCommand(nil, &model.CommandArgs{
		Command: "/mass_add", ChannelId: "channel", TeamId: "team", UserId: "admin",
	})
	if err != nil || response == nil || response.ResponseType != model.CommandResponseTypeEphemeral || !strings.Contains(response.Text, "Could not load this channel") {
		t.Fatalf("response=%+v err=%v", response, err)
	}
}

type pagedMassAddAPI struct {
	plugin.API
	pages []int
	added int
}

func (*pagedMassAddAPI) LogDebug(string, ...any) {}
func (*pagedMassAddAPI) GetChannel(string) (*model.Channel, *model.AppError) {
	return &model.Channel{Id: "channel", TeamId: "team", Type: model.ChannelTypeOpen}, nil
}
func (*pagedMassAddAPI) HasPermissionToChannel(string, string, *model.Permission) bool { return true }
func (a *pagedMassAddAPI) GetUsersInTeam(_ string, page, perPage int) ([]*model.User, *model.AppError) {
	a.pages = append(a.pages, page)
	users := make([]*model.User, 0, perPage)
	if page < 2 {
		for i := 0; i < perPage; i++ {
			users = append(users, &model.User{Id: fmt.Sprintf("user-%d", page*perPage+i)})
		}
	}
	return users, nil
}
func (a *pagedMassAddAPI) AddUserToChannel(_, userID, _ string) (*model.ChannelMember, *model.AppError) {
	a.added++
	return &model.ChannelMember{UserId: userID}, nil
}
func (*pagedMassAddAPI) SendEphemeralPost(string, *model.Post) *model.Post { return &model.Post{} }

func TestMassAddPagesThroughTheWholeTeam(t *testing.T) {
	api := &pagedMassAddAPI{}
	p := &Plugin{configuration: &configuration{MassAddEnabled: true}, pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	if _, err := p.ExecuteCommand(nil, &model.CommandArgs{Command: "/mass_add", ChannelId: "channel", TeamId: "team", UserId: "admin"}); err != nil {
		t.Fatal(err)
	}
	if api.added != 200 || len(api.pages) != 3 || api.pages[0] != 0 || api.pages[1] != 1 || api.pages[2] != 2 {
		t.Fatalf("added=%d pages=%v", api.added, api.pages)
	}
}
