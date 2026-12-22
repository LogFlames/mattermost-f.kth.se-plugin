package main

import (
	"net/http"
	"slices"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type onboardingTestAPI struct {
	plugin.API
	teams    map[string]bool
	added    []string
	failedID string
	logs     []string
}

func (a *onboardingTestAPI) LogError(message string, _ ...any) {
	a.logs = append(a.logs, message)
}

func (a *onboardingTestAPI) GetTeam(teamID string) (*model.Team, *model.AppError) {
	return &model.Team{Id: teamID, Name: teamID}, nil
}

func (a *onboardingTestAPI) GetTeamMember(teamID, userID string) (*model.TeamMember, *model.AppError) {
	if a.teams[teamID] {
		return &model.TeamMember{TeamId: teamID, UserId: userID}, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}

func (a *onboardingTestAPI) CreateTeamMember(teamID, userID string) (*model.TeamMember, *model.AppError) {
	if teamID == a.failedID {
		return nil, &model.AppError{StatusCode: http.StatusServiceUnavailable}
	}
	a.teams[teamID] = true
	a.added = append(a.added, teamID)
	return &model.TeamMember{TeamId: teamID, UserId: userID}, nil
}

func TestOnboardingAuthMethods(t *testing.T) {
	for method, service := range onboardingAuthServices {
		t.Run(method, func(t *testing.T) {
			config := &configuration{OnboardingEnabled: true, OnboardingAuthMethods: []string{method}}
			if !config.onboards(service) || config.onboards("unknown-service") {
				t.Fatalf("incorrect matching for %s", method)
			}
			config.OnboardingEnabled = false
			if config.onboards(service) {
				t.Fatal("disabled onboarding matched")
			}
		})
	}
	if (&configuration{OnboardingEnabled: true, OnboardingAuthMethods: []string{"unknown"}}).onboards("") {
		t.Fatal("unknown selection matched email")
	}
	if (&configuration{OnboardingEnabled: true}).onboards(model.ServiceOpenid) {
		t.Fatal("empty selection matched")
	}
}

func TestUserCreatedOnboardsSelectedUsersInline(t *testing.T) {
	api := &onboardingTestAPI{teams: make(map[string]bool)}
	p := &Plugin{configuration: &configuration{
		OnboardingEnabled: true, OnboardingAuthMethods: []string{"openid"},
		OnboardingDefaultTeams: []string{"first", "second"},
	}}
	p.SetAPI(api)

	p.UserHasBeenCreated(nil, &model.User{Id: "user", AuthService: model.ServiceOpenid})
	if !slices.Equal(api.added, []string{"first", "second"}) {
		t.Fatalf("new user was not added inline: %v", api.added)
	}
	if len(api.logs) != 0 {
		t.Fatalf("unexpected onboarding error: %v", api.logs)
	}

	p.UserHasBeenCreated(nil, &model.User{Id: "other", AuthService: model.UserAuthServiceSaml})
	p.UserHasBeenCreated(nil, &model.User{Id: "bot", AuthService: model.ServiceOpenid, IsBot: true})
	if !slices.Equal(api.added, []string{"first", "second"}) {
		t.Fatalf("ineligible users were processed: %v", api.added)
	}
}

func TestUserCreatedReportsInlineOnboardingFailure(t *testing.T) {
	api := &onboardingTestAPI{teams: make(map[string]bool), failedID: "second"}
	p := &Plugin{configuration: &configuration{
		OnboardingEnabled: true, OnboardingAuthMethods: []string{"openid"},
		OnboardingDefaultTeams: []string{"first", "second"},
	}}
	p.SetAPI(api)

	p.UserHasBeenCreated(nil, &model.User{Id: "user", AuthService: model.ServiceOpenid})
	if !slices.Equal(api.added, []string{"first"}) {
		t.Fatalf("successful work was not retained after partial failure: %v", api.added)
	}
	if len(api.logs) == 0 {
		t.Fatal("inline onboarding failure was not reported")
	}
}
