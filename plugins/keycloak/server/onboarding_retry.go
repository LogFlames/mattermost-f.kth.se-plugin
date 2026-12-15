package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/onboarding"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

const onboardingRetryPrefix = "onboarding_retry_"

type onboardingRetry struct {
	UserID     string   `json:"user_id"`
	Nonce      string   `json:"nonce"`
	ChannelIDs []string `json:"channel_ids,omitempty"`
	TeamID     string   `json:"team_id,omitempty"`
	Full       bool     `json:"full"`
	MuteOnly   bool     `json:"mute_only,omitempty"`
}

func (p *Plugin) queueMuteRetry(userID string) error {
	if !model.IsValidId(userID) {
		return fmt.Errorf("invalid onboarding user ID")
	}
	data, err := json.Marshal(onboardingRetry{UserID: userID, Nonce: model.NewId(), MuteOnly: true})
	if err != nil {
		return err
	}
	if appErr := p.API.KVSet(onboardingRetryPrefix+"mute_"+userID, data); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Plugin) queueOnboardingRetry(userID string) error {
	if !model.IsValidId(userID) {
		return fmt.Errorf("invalid onboarding user ID")
	}
	data, err := json.Marshal(onboardingRetry{UserID: userID, Nonce: model.NewId(), Full: true})
	if err != nil {
		return err
	}
	if appErr := p.API.KVSet(onboardingRetryPrefix+userID, data); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Plugin) queueReviewedChannelRetry(userID, teamID, channelID string) error {
	if !model.IsValidId(userID) || !model.IsValidId(teamID) || !model.IsValidId(channelID) {
		return fmt.Errorf("invalid reviewed onboarding retry")
	}
	data, err := json.Marshal(onboardingRetry{UserID: userID, TeamID: teamID, ChannelIDs: []string{channelID}, Nonce: model.NewId()})
	if err != nil {
		return err
	}
	if appErr := p.API.KVSet(onboardingRetryPrefix+model.NewId(), data); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Plugin) runOnboardingRetries(ctx context.Context) {
	if config := p.getConfiguration(); !config.InternationalStudents_OnOffBool {
		return
	}
	lock, err := cluster.NewMutex(p.API, "onboarding_retries")
	if err != nil {
		p.reportError("Could not create onboarding retry lock", "error", err)
		return
	}
	if err := lock.LockWithContext(ctx); err != nil {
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
		if ctx.Err() != nil {
			return
		}
		if config := p.getConfiguration(); !config.InternationalStudents_OnOffBool {
			return
		}
		data, appErr := p.API.KVGet(key)
		if appErr != nil {
			p.reportError("Could not load onboarding retry", "key", key, "error", appErr)
			continue
		}
		var job onboardingRetry
		if err := json.Unmarshal(data, &job); err != nil || !model.IsValidId(job.UserID) ||
			(job.Full && (job.MuteOnly || key != onboardingRetryPrefix+job.UserID)) ||
			(job.MuteOnly && key != onboardingRetryPrefix+"mute_"+job.UserID) ||
			(!job.Full && !job.MuteOnly && (!model.IsValidId(job.TeamID) || len(job.ChannelIDs) != 1 || !model.IsValidId(job.ChannelIDs[0]))) {
			p.reportError("Invalid onboarding retry", "key", key)
			continue
		}
		config := p.getConfiguration()
		channels := job.ChannelIDs
		var retryErr error
		if job.Full {
			channels = config.InternationalStudents_DefaultChannels
			englishTeams, err := onboarding.GetTeams(p.API, config.InternationalStudents_DefaultEnglishTeams)
			retryErr = firstError(retryErr, err)
			swedishTeams, err := onboarding.GetTeams(p.API, config.InternationalStudents_DefaultSwedishTeams)
			retryErr = firstError(retryErr, err)
			retryErr = firstError(retryErr, onboarding.AddUserToTeams(p.API, job.UserID, append(englishTeams, swedishTeams...), p.internationalOnboardingEnabled))
			if !p.internationalOnboardingEnabled() {
				return
			}
			retryErr = firstError(retryErr, p.addInternationalStudentToConfig(job.UserID))
		} else if !job.MuteOnly {
			member, memberErr := p.API.GetTeamMember(job.TeamID, job.UserID)
			if memberErr != nil || member == nil || member.DeleteAt != 0 {
				p.reportError("Reviewed onboarding retry could not verify team membership", "user_id", job.UserID, "team_id", job.TeamID)
				continue
			}
			user, userErr := p.API.GetUser(job.UserID)
			if userErr != nil || user == nil || user.DeleteAt != 0 {
				p.reportError("Reviewed onboarding retry could not verify active user", "user_id", job.UserID)
				continue
			}
		}
		if !job.MuteOnly {
			retryErr = firstError(retryErr, p.addInternationalStudentToChannels(job.UserID, channels))
		}
		if job.Full || job.MuteOnly {
			retryErr = firstError(retryErr, p.muteExistingDefaultChannels(job.UserID))
		}
		if retryErr != nil {
			if !p.internationalOnboardingEnabled() || ctx.Err() != nil {
				return
			}
			p.reportError("International student onboarding retry failed", "user_id", job.UserID, "error", retryErr)
			continue
		}
		if !p.internationalOnboardingEnabled() || ctx.Err() != nil {
			return
		}
		if _, appErr := p.API.KVSetWithOptions(key, nil, model.PluginKVSetOptions{Atomic: true, OldValue: data}); appErr != nil {
			p.reportError("Could not finish onboarding retry", "user_id", job.UserID, "error", appErr)
		}
	}
}
