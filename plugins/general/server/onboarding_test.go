package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type onboardingTestAPI struct {
	plugin.API
	kv           map[string][]byte
	user         *model.User
	userErr      *model.AppError
	members      map[string]bool
	added        []string
	failedTeam   string
	queueErr     *model.AppError
	logs         []string
	onAdd        func()
	beforeDelete func()
	beforeUpdate func()
	config       *configuration
}

func (a *onboardingTestAPI) LogError(message string, _ ...any) { a.logs = append(a.logs, message) }
func (a *onboardingTestAPI) LoadPluginConfiguration(dest any) error {
	*dest.(*configuration) = *a.config
	return nil
}
func (a *onboardingTestAPI) KVSet(key string, value []byte) *model.AppError {
	if a.queueErr != nil {
		return a.queueErr
	}
	a.kv[key] = bytes.Clone(value)
	return nil
}
func (a *onboardingTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	return bytes.Clone(a.kv[key]), nil
}
func (a *onboardingTestAPI) KVSetWithOptions(key string, value []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
	if value != nil && strings.HasPrefix(key, onboardingRetryPrefix) && a.beforeUpdate != nil {
		callback := a.beforeUpdate
		a.beforeUpdate = nil
		callback()
	}
	if value == nil && strings.HasPrefix(key, onboardingRetryPrefix) && a.beforeDelete != nil {
		callback := a.beforeDelete
		a.beforeDelete = nil
		callback()
	}
	if options.Atomic && !bytes.Equal(a.kv[key], options.OldValue) {
		return false, nil
	}
	if value == nil {
		delete(a.kv, key)
	} else {
		a.kv[key] = bytes.Clone(value)
	}
	return true, nil
}
func (a *onboardingTestAPI) KVList(page, perPage int) ([]string, *model.AppError) {
	keys := make([]string, 0, len(a.kv))
	for key := range a.kv {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys[min(page*perPage, len(keys)):min((page+1)*perPage, len(keys))], nil
}
func (a *onboardingTestAPI) GetUser(string) (*model.User, *model.AppError) {
	return a.user, a.userErr
}
func (a *onboardingTestAPI) GetTeam(teamID string) (*model.Team, *model.AppError) {
	return &model.Team{Id: teamID, Name: teamID}, nil
}
func (a *onboardingTestAPI) GetTeamMember(teamID, userID string) (*model.TeamMember, *model.AppError) {
	if a.members[teamID] {
		return &model.TeamMember{TeamId: teamID, UserId: userID}, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *onboardingTestAPI) CreateTeamMember(teamID, _ string) (*model.TeamMember, *model.AppError) {
	if teamID == a.failedTeam {
		return nil, &model.AppError{StatusCode: http.StatusServiceUnavailable}
	}
	a.members[teamID] = true
	a.added = append(a.added, teamID)
	if a.onAdd != nil {
		callback := a.onAdd
		a.onAdd = nil
		callback()
	}
	return &model.TeamMember{TeamId: teamID}, nil
}

func newOnboardingTestPlugin() (*Plugin, *onboardingTestAPI, string) {
	user := &model.User{Id: model.NewId(), CreateAt: time.Now().UnixMilli(), AuthService: model.ServiceOpenid}
	api := &onboardingTestAPI{kv: map[string][]byte{}, members: map[string]bool{}, user: user}
	p := &Plugin{configuration: &configuration{OnboardingEnabled: true, OnboardingAuthMethods: []string{"openid"}}}
	p.SetAPI(api)
	return p, api, onboardingRetryPrefix + user.Id
}

func readOnboardingJob(t *testing.T, data []byte) onboardingJob {
	t.Helper()
	var job onboardingJob
	if err := json.Unmarshal(data, &job); err != nil {
		t.Fatal(err)
	}
	return job
}

func makeOnboardingDue(t *testing.T, api *onboardingTestAPI, key string) {
	t.Helper()
	job := readOnboardingJob(t, api.kv[key])
	job.NextAttemptAt = 0
	data, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	api.kv[key] = data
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
	p, api, _ := newOnboardingTestPlugin()
	api.config = &configuration{OnboardingAuthMethods: []string{"unknown"}}
	if err := p.OnConfigurationChange(); err == nil {
		t.Fatal("unknown configured method was accepted")
	}
}

func TestOnboardingRetriesUseCurrentTeamsAndBackoff(t *testing.T) {
	p, api, key := newOnboardingTestPlugin()
	p.configuration.OnboardingDefaultTeams = []string{"first", "second"}
	api.failedTeam = "second"
	p.UserHasBeenCreated(nil, api.user)
	for attempt := 1; attempt <= 3; attempt++ {
		p.runOnboardingRetries(context.Background())
		job := readOnboardingJob(t, api.kv[key])
		if job.Attempts != attempt {
			t.Fatalf("attempts = %d, want %d", job.Attempts, attempt)
		}
		delay := time.Until(time.UnixMilli(job.NextAttemptAt))
		want := 30 * time.Second
		if attempt == 3 {
			want = time.Hour
		}
		if delay < want-5*time.Second || delay > want {
			t.Fatalf("retry %d delay = %s, want approximately %s", attempt, delay, want)
		}
		logCount := len(api.logs)
		p.runOnboardingRetries(context.Background())
		if len(api.logs) != logCount {
			t.Fatal("attempted retry before scheduled time")
		}
		makeOnboardingDue(t, api, key)
	}
	if !slices.Equal(api.added, []string{"first"}) || len(api.logs) != 3 {
		t.Fatalf("partial results or error reporting incorrect: added=%v logs=%v", api.added, api.logs)
	}
	api.failedTeam = ""
	p.configuration.OnboardingDefaultTeams = []string{"first", "third"}
	p.runOnboardingRetries(context.Background())
	if !slices.Equal(api.added, []string{"first", "third"}) || api.kv[key] != nil {
		t.Fatalf("current teams not applied or job not completed: %v", api.added)
	}
}

func TestOnboardingRetryEligibilityAndExpiry(t *testing.T) {
	for _, tc := range []struct {
		name       string
		change     func(*Plugin, *onboardingTestAPI)
		wantJob    bool
		wantReport string
	}{
		{"disabled", func(p *Plugin, _ *onboardingTestAPI) { p.configuration.OnboardingEnabled = false }, true, ""},
		{"auth changed", func(_ *Plugin, api *onboardingTestAPI) { api.user.AuthService = model.UserAuthServiceSaml }, false, "ineligible"},
		{"deleted", func(_ *Plugin, api *onboardingTestAPI) { api.user.DeleteAt = 1 }, false, "ineligible"},
		{"bot", func(_ *Plugin, api *onboardingTestAPI) { api.user.IsBot = true }, false, "ineligible"},
		{"expired", func(_ *Plugin, api *onboardingTestAPI) { api.user.CreateAt -= onboardingLifetime.Milliseconds() }, false, "expired"},
		{"lookup unavailable", func(_ *Plugin, api *onboardingTestAPI) { api.userErr = &model.AppError{StatusCode: 500} }, true, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, api, key := newOnboardingTestPlugin()
			p.configuration.OnboardingDefaultTeams = []string{"team"}
			tc.change(p, api)
			if err := p.queueOnboarding(api.user); err != nil {
				t.Fatal(err)
			}
			p.runOnboardingRetries(context.Background())
			if (api.kv[key] != nil) != tc.wantJob || len(api.added) != 0 {
				t.Fatalf("unexpected job or side effects: job=%v added=%v", api.kv[key] != nil, api.added)
			}
			if tc.wantReport != "" && !strings.Contains(fmt.Sprint(api.logs), tc.wantReport) {
				t.Fatalf("missing report: %v", api.logs)
			}
		})
	}
}

func TestOnboardingRechecksEligibilityAndPreservesNewWork(t *testing.T) {
	t.Run("disabled during work", func(t *testing.T) {
		p, api, key := newOnboardingTestPlugin()
		p.configuration.OnboardingDefaultTeams = []string{"first", "second"}
		p.UserHasBeenCreated(nil, api.user)
		api.onAdd = func() { p.configuration.OnboardingEnabled = false }
		p.runOnboardingRetries(context.Background())
		if !slices.Equal(api.added, []string{"first"}) || api.kv[key] == nil {
			t.Fatalf("disabled work continued or disappeared: %v", api.added)
		}
	})
	t.Run("auth change during work", func(t *testing.T) {
		p, api, key := newOnboardingTestPlugin()
		p.configuration.OnboardingDefaultTeams = []string{"first", "second"}
		p.UserHasBeenCreated(nil, api.user)
		api.onAdd = func() { api.user.AuthService = model.UserAuthServiceSaml }
		p.runOnboardingRetries(context.Background())
		if !slices.Equal(api.added, []string{"first"}) || api.kv[key] != nil || !strings.Contains(fmt.Sprint(api.logs), "ineligible") {
			t.Fatalf("ineligible work continued or was not discarded: %v", api.added)
		}
	})
	t.Run("expiry continues while disabled", func(t *testing.T) {
		p, api, key := newOnboardingTestPlugin()
		api.user.CreateAt -= onboardingLifetime.Milliseconds()
		if err := p.queueOnboarding(api.user); err != nil {
			t.Fatal(err)
		}
		p.configuration.OnboardingEnabled = false
		p.runOnboardingRetries(context.Background())
		if api.kv[key] == nil {
			t.Fatal("disabled worker removed the job")
		}
		p.configuration.OnboardingEnabled = true
		p.runOnboardingRetries(context.Background())
		if api.kv[key] != nil || len(api.added) != 0 || !strings.Contains(fmt.Sprint(api.logs), "expired") {
			t.Fatal("expired job was not discarded after re-enabling")
		}
	})
	t.Run("new job survives completion", func(t *testing.T) {
		p, api, key := newOnboardingTestPlugin()
		p.UserHasBeenCreated(nil, api.user)
		old := bytes.Clone(api.kv[key])
		api.beforeDelete = func() {
			if err := p.queueOnboarding(api.user); err != nil {
				t.Fatal(err)
			}
		}
		p.runOnboardingRetries(context.Background())
		if api.kv[key] == nil || bytes.Equal(api.kv[key], old) {
			t.Fatal("newer job was removed")
		}
	})
	t.Run("new job survives failed retry", func(t *testing.T) {
		p, api, key := newOnboardingTestPlugin()
		p.configuration.OnboardingDefaultTeams = []string{"team"}
		api.failedTeam = "team"
		p.UserHasBeenCreated(nil, api.user)
		api.beforeUpdate = func() {
			if err := p.queueOnboarding(api.user); err != nil {
				t.Fatal(err)
			}
		}
		p.runOnboardingRetries(context.Background())
		job := readOnboardingJob(t, api.kv[key])
		if job.Attempts != 0 || job.NextAttemptAt != 0 {
			t.Fatal("retry overwrote newer work")
		}
	})
	t.Run("restart respects retry schedule", func(t *testing.T) {
		p, api, key := newOnboardingTestPlugin()
		p.configuration.OnboardingDefaultTeams = []string{"team"}
		api.failedTeam = "team"
		p.UserHasBeenCreated(nil, api.user)
		p.runOnboardingRetries(context.Background())
		restarted := &Plugin{configuration: p.configuration}
		restarted.SetAPI(api)
		api.failedTeam = ""
		restarted.runOnboardingRetries(context.Background())
		if len(api.added) != 0 || api.kv[key] == nil {
			t.Fatal("restart ignored the retry schedule")
		}
		makeOnboardingDue(t, api, key)
		restarted.runOnboardingRetries(context.Background())
		if !slices.Equal(api.added, []string{"team"}) || api.kv[key] != nil {
			t.Fatal("restart did not resume due work")
		}
	})
	t.Run("queue failure prevents work", func(t *testing.T) {
		p, api, key := newOnboardingTestPlugin()
		api.queueErr = &model.AppError{StatusCode: 500}
		p.UserHasBeenCreated(nil, api.user)
		if api.kv[key] != nil || len(api.added) != 0 || !strings.Contains(fmt.Sprint(api.logs), "queue") {
			t.Fatal("queue failure was not reported")
		}
	})
	t.Run("email onboarding excludes bots", func(t *testing.T) {
		p, api, key := newOnboardingTestPlugin()
		p.configuration.OnboardingAuthMethods = []string{"email"}
		api.user.AuthService = ""
		api.user.IsBot = true
		p.UserHasBeenCreated(nil, api.user)
		if api.kv[key] != nil {
			t.Fatal("bot was queued for onboarding")
		}
	})
	t.Run("invalid queued data is reported", func(t *testing.T) {
		p, api, key := newOnboardingTestPlugin()
		api.kv[key] = []byte(`{"user_id":`)
		p.runOnboardingRetries(context.Background())
		if api.kv[key] == nil || !strings.Contains(fmt.Sprint(api.logs), "Invalid onboarding retry") {
			t.Fatal("invalid job was not retained and reported")
		}
	})
}
