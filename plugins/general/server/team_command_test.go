package main

import (
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type teamCommandTestAPI struct {
	plugin.API
	teams       []*model.Team
	memberTeams []*model.Team
	joined      string
	left        string
}

func (a *teamCommandTestAPI) GetTeamByName(name string) (*model.Team, *model.AppError) {
	for _, team := range a.teams {
		if team.Name == name {
			return team, nil
		}
	}
	return nil, nil
}

func (a *teamCommandTestAPI) GetTeamsForUser(string) ([]*model.Team, *model.AppError) {
	return a.memberTeams, nil
}

func (a *teamCommandTestAPI) GetTeams() ([]*model.Team, *model.AppError) {
	return a.teams, nil
}

func (a *teamCommandTestAPI) CreateTeamMember(teamID, _ string) (*model.TeamMember, *model.AppError) {
	a.joined = teamID
	return &model.TeamMember{TeamId: teamID}, nil
}

func (a *teamCommandTestAPI) DeleteTeamMember(teamID, _, _ string) *model.AppError {
	a.left = teamID
	return nil
}

func TestTeamCommandJoinLeaveAndList(t *testing.T) {
	member := &model.Team{Id: "member-id", Name: "member", DisplayName: "Member", Description: "Member team", AllowOpenInvite: false}
	public := &model.Team{Id: "public-id", Name: "public", DisplayName: "Public", Description: "Public team", AllowOpenInvite: true}
	private := &model.Team{Id: "private-id", Name: "private", DisplayName: "Private", Description: "Private team", AllowOpenInvite: false}
	api := &teamCommandTestAPI{teams: []*model.Team{private, public, member}, memberTeams: []*model.Team{member, private}}
	p := &Plugin{configuration: &configuration{TeamCommandsEnabled: true}}
	p.SetAPI(api)

	response, err := p.ExecuteCommand(nil, &model.CommandArgs{UserId: "user", Command: "/team join public"})
	if err != nil || response == nil || response.Text == "" ||
		!strings.Contains(response.Text, public.DisplayName) || !strings.Contains(response.Text, public.Name) ||
		api.joined != public.Id {
		t.Fatalf("join response=%+v err=%v joined=%s", response, err, api.joined)
	}

	response, err = p.ExecuteCommand(nil, &model.CommandArgs{UserId: "user", Command: "/team leave member"})
	if err != nil || response == nil || response.Text == "" ||
		!strings.Contains(response.Text, member.DisplayName) || !strings.Contains(response.Text, member.Name) ||
		api.left != member.Id {
		t.Fatalf("leave response=%+v err=%v left=%s", response, err, api.left)
	}

	response, err = p.ExecuteCommand(nil, &model.CommandArgs{UserId: "user", Command: "/team list"})
	if err != nil || response == nil {
		t.Fatalf("list response=%+v err=%v", response, err)
	}
	for _, value := range []string{
		public.DisplayName, public.Name, public.Description,
		member.DisplayName, member.Name, member.Description,
		private.DisplayName, private.Name, private.Description,
	} {
		if !strings.Contains(response.Text, value) {
			t.Errorf("team list omitted %q: %s", value, response.Text)
		}
	}
	if strings.Index(response.Text, member.DisplayName) > strings.Index(response.Text, private.DisplayName) {
		t.Errorf("member teams are not sorted: %s", response.Text)
	}
	if strings.Count(response.Text, "/team join ") != 1 ||
		!strings.Contains(response.Text, "/team join "+public.Name) ||
		strings.Contains(response.Text, "/team join "+member.Name) ||
		strings.Contains(response.Text, "/team join "+private.Name) {
		t.Fatalf("join command should only be offered for the public team: %s", response.Text)
	}
}

func TestTeamCommandRejectsPrivateTeamJoin(t *testing.T) {
	private := &model.Team{Id: "private-id", Name: "private", DisplayName: "Private", AllowOpenInvite: false}
	api := &teamCommandTestAPI{teams: []*model.Team{private}}
	p := &Plugin{configuration: &configuration{TeamCommandsEnabled: true}}
	p.SetAPI(api)

	response, err := p.ExecuteCommand(nil, &model.CommandArgs{UserId: "user", Command: "/team join private"})
	if err != nil || response == nil || response.Text == "" || api.joined != "" {
		t.Fatalf("private join response=%+v err=%v joined=%s", response, err, api.joined)
	}
}

type memberCommandTestAPI struct {
	plugin.API
	user        *model.User
	team        *model.Team
	permission  *model.Permission
	added       string
	removed     string
	addedTeam   string
	removedTeam string
	member      bool
}

func (a *memberCommandTestAPI) HasPermissionToTeam(_ string, _ string, permission *model.Permission) bool {
	return permission == a.permission
}

func (a *memberCommandTestAPI) GetUserByUsername(string) (*model.User, *model.AppError) {
	return a.user, nil
}

func (a *memberCommandTestAPI) GetTeamByName(string) (*model.Team, *model.AppError) {
	return a.team, nil
}

func (a *memberCommandTestAPI) GetChannel(string) (*model.Channel, *model.AppError) {
	return &model.Channel{TeamId: "team", Type: model.ChannelTypeOpen}, nil
}

func (a *memberCommandTestAPI) GetTeam(string) (*model.Team, *model.AppError) {
	return a.team, nil
}

func (a *memberCommandTestAPI) GetTeamMember(_, _ string) (*model.TeamMember, *model.AppError) {
	if a.member {
		return &model.TeamMember{}, nil
	}
	return nil, &model.AppError{StatusCode: 404, Id: "app.team_member.get_by_teamid_userid.app_error"}
}

func (a *memberCommandTestAPI) CreateTeamMember(teamID, userID string) (*model.TeamMember, *model.AppError) {
	a.addedTeam = teamID
	a.added = userID
	a.member = true
	return &model.TeamMember{}, nil
}

func (a *memberCommandTestAPI) DeleteTeamMember(teamID, userID, _ string) *model.AppError {
	a.removedTeam = teamID
	a.removed = userID
	a.member = false
	return nil
}

func TestMemberCommandRequiresOperationPermissionAndSupportsAtSign(t *testing.T) {
	api := &memberCommandTestAPI{user: &model.User{Id: "target-id", Username: "target"}, team: &model.Team{Id: "other-team", Name: "other", DisplayName: "Other"}}
	p := &Plugin{configuration: &configuration{TeamCommandsEnabled: true}}
	p.SetAPI(api)

	response, err := p.ExecuteCommand(nil, &model.CommandArgs{UserId: "admin", TeamId: "team", Command: "/member add @target"})
	if err != nil || response == nil || response.Text == "" || api.added != "" {
		t.Fatalf("unauthorized add response=%+v err=%v added=%s", response, err, api.added)
	}

	api.permission = model.PermissionAddUserToTeam
	response, err = p.ExecuteCommand(nil, &model.CommandArgs{UserId: "admin", TeamId: "team", Command: "/member add target"})
	if err != nil || response == nil || !strings.Contains(response.Text, api.user.Username) || api.added != "target-id" {
		t.Fatalf("add response=%+v err=%v added=%s", response, err, api.added)
	}

	api.permission = model.PermissionRemoveUserFromTeam
	response, err = p.ExecuteCommand(nil, &model.CommandArgs{UserId: "admin", TeamId: "team", Command: "/member remove @target"})
	if err != nil || response == nil || !strings.Contains(response.Text, api.user.Username) || api.removed != "target-id" {
		t.Fatalf("remove response=%+v err=%v removed=%s", response, err, api.removed)
	}

	api.permission = model.PermissionAddUserToTeam
	response, err = p.ExecuteCommand(nil, &model.CommandArgs{UserId: "admin", Command: "/member add @target other"})
	if err != nil || response == nil || !strings.Contains(response.Text, api.team.DisplayName) || api.added != "target-id" {
		t.Fatalf("explicit-team add response=%+v err=%v added=%s", response, err, api.added)
	}
}

func TestMemberCommandHandlesNilRPCResults(t *testing.T) {
	for _, command := range []string{"/member add @target", "/member add @target missing"} {
		api := &memberCommandTestAPI{user: &model.User{Id: "user", Username: "target"}}
		p := &Plugin{configuration: &configuration{TeamCommandsEnabled: true}}
		p.SetAPI(api)
		response, err := p.ExecuteCommand(nil, &model.CommandArgs{UserId: "admin", TeamId: "team", ChannelId: "channel", Command: command})
		if err != nil || response == nil || response.Text == "" {
			t.Fatalf("command %q response=%+v err=%v", command, response, err)
		}
	}
}
