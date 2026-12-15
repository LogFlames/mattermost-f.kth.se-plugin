package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/onboarding"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

const (
	onboardingRetryPrefix = "onboarding_retry_"
	onboardingLifetime    = 24 * time.Hour
)

var onboardingAuthServices = map[string]string{
	"email":     "",
	"ldap":      model.UserAuthServiceLdap,
	"saml":      model.UserAuthServiceSaml,
	"openid":    model.ServiceOpenid,
	"gitlab":    model.ServiceGitlab,
	"google":    model.ServiceGoogle,
	"office365": model.ServiceOffice365,
}

var (
	errOnboardingPaused     = errors.New("onboarding disabled")
	errOnboardingIneligible = errors.New("user no longer eligible")
	errOnboardingExpired    = errors.New("onboarding expired")
)

func (c *configuration) onboards(service string) bool {
	if !c.OnboardingEnabled {
		return false
	}
	for _, method := range c.OnboardingAuthMethods {
		if value, ok := onboardingAuthServices[method]; ok && value == service {
			return true
		}
	}
	return false
}

type onboardingJob struct {
	UserID        string `json:"user_id"`
	CreatedAt     int64  `json:"created_at"`
	Nonce         string `json:"nonce"`
	Attempts      int    `json:"attempts"`
	NextAttemptAt int64  `json:"next_attempt_at"`
}

func (p *Plugin) queueOnboarding(user *model.User) error {
	if !model.IsValidId(user.Id) || user.CreateAt <= 0 {
		return fmt.Errorf("invalid onboarding user ID or creation time")
	}
	data, err := json.Marshal(onboardingJob{UserID: user.Id, CreatedAt: user.CreateAt, Nonce: model.NewId()})
	if err != nil {
		return err
	}
	if appErr := p.API.KVSet(onboardingRetryPrefix+user.Id, data); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Plugin) checkOnboarding(ctx context.Context, job onboardingJob) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !p.getConfiguration().OnboardingEnabled {
		return errOnboardingPaused
	}
	if time.Now().UnixMilli()-job.CreatedAt >= onboardingLifetime.Milliseconds() {
		return errOnboardingExpired
	}
	user, appErr := p.API.GetUser(job.UserID)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return errOnboardingIneligible
		}
		return fmt.Errorf("load onboarding user: %w", appErr)
	}
	if user == nil {
		return fmt.Errorf("load onboarding user returned no user")
	}
	if user.IsBot || user.DeleteAt != 0 || !p.getConfiguration().onboards(user.AuthService) {
		if !p.getConfiguration().OnboardingEnabled {
			return errOnboardingPaused
		}
		return errOnboardingIneligible
	}
	return nil
}

func (p *Plugin) finishOnboarding(key string, data []byte) (bool, error) {
	deleted, appErr := p.API.KVSetWithOptions(key, nil, model.PluginKVSetOptions{Atomic: true, OldValue: data})
	if appErr != nil {
		return false, appErr
	}
	return deleted, nil
}

func (p *Plugin) runOnboardingRetries(ctx context.Context) {
	if !p.getConfiguration().OnboardingEnabled {
		return
	}
	lock, err := cluster.NewMutex(p.API, "general_onboarding_retries")
	if err != nil {
		p.reportError("Could not create onboarding retry lock", "error", err)
		return
	}
	if err := lock.LockWithContext(ctx); err != nil {
		if ctx.Err() == nil {
			p.reportError("Could not acquire onboarding retry lock", "error", err)
		}
		return
	}
	defer lock.Unlock()

	var keys []string
	for page := 0; ; page++ {
		batch, appErr := p.API.KVList(page, 100)
		if appErr != nil {
			p.reportError("Could not list onboarding retries", "error", appErr)
			return
		}
		for _, key := range batch {
			if strings.HasPrefix(key, onboardingRetryPrefix) {
				keys = append(keys, key)
			}
		}
		if len(batch) < 100 {
			break
		}
	}
	for _, key := range keys {
		if ctx.Err() != nil || !p.getConfiguration().OnboardingEnabled {
			return
		}
		data, appErr := p.API.KVGet(key)
		if appErr != nil {
			p.reportError("Could not load onboarding retry", "key", key, "error", appErr)
			continue
		}
		var job onboardingJob
		if err := json.Unmarshal(data, &job); err != nil || !model.IsValidId(job.UserID) ||
			!model.IsValidId(job.Nonce) || job.CreatedAt <= 0 || job.Attempts < 0 ||
			job.NextAttemptAt < 0 || key != onboardingRetryPrefix+job.UserID {
			p.reportError("Invalid onboarding retry", "key", key)
			continue
		}
		if time.Now().UnixMilli() < job.NextAttemptAt && time.Now().UnixMilli()-job.CreatedAt < onboardingLifetime.Milliseconds() {
			continue
		}
		err := p.checkOnboarding(ctx, job)
		if err == nil {
			teams, teamErr := onboarding.GetTeams(p.API, slices.Clone(p.getConfiguration().OnboardingDefaultTeams))
			err = teamErr
			if err == nil {
				var eligibilityErr error
				err = onboarding.AddUserToTeams(p.API, job.UserID, teams, func() bool {
					eligibilityErr = p.checkOnboarding(ctx, job)
					return eligibilityErr == nil
				})
				if eligibilityErr != nil {
					err = eligibilityErr
				}
			}
		}
		if err == nil {
			err = p.checkOnboarding(ctx, job)
		}
		if errors.Is(err, errOnboardingPaused) || ctx.Err() != nil {
			return
		}
		if err != nil && !errors.Is(err, errOnboardingExpired) && !errors.Is(err, errOnboardingIneligible) {
			p.reportError("Onboarding attempt failed", "user_id", job.UserID, "error", err)
			job.Attempts++
			delay := 30 * time.Second
			if job.Attempts >= 3 {
				delay = time.Hour
			}
			job.NextAttemptAt = time.Now().Add(delay).UnixMilli()
			updated, marshalErr := json.Marshal(job)
			if marshalErr != nil {
				p.reportError("Could not encode onboarding retry", "user_id", job.UserID, "error", marshalErr)
				continue
			}
			if _, appErr := p.API.KVSetWithOptions(key, updated, model.PluginKVSetOptions{Atomic: true, OldValue: data}); appErr != nil {
				p.reportError("Could not schedule onboarding retry", "user_id", job.UserID, "error", appErr)
			}
			continue
		}
		deleted, deleteErr := p.finishOnboarding(key, data)
		if deleteErr != nil {
			p.reportError("Could not finish onboarding retry", "user_id", job.UserID, "error", deleteErr)
		} else if deleted && errors.Is(err, errOnboardingExpired) {
			p.reportError("Onboarding retry expired", "user_id", job.UserID)
		} else if deleted && errors.Is(err, errOnboardingIneligible) {
			p.reportError("Onboarding retry discarded for ineligible user", "user_id", job.UserID)
		}
	}
}
