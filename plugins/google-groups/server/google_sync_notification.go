package main

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

const defaultGoogleGroupsSyncAddedDMText = "You were added to {{channel}} because your membership is synchronized with Google Group {{group}}. If you leave, the sync may add you again. Contact {{creator}}, who created the sync, for help."
const defaultGoogleGroupsTeamSyncAddedDMText = "You were added to {{team}} because your membership is synchronized with the Google Group {{group}}. If you leave, the sync may add you again. Contact {{creator}}, who created the sync, for help."

func (p *Plugin) notifyGoogleGroupSyncAddition(job googleGroupSync, userID string) error {
	if strings.TrimSpace(job.GroupEmail) == "" {
		return fmt.Errorf("sync Google Group address is unavailable")
	}
	team, appErr := p.API.GetTeam(job.TeamID)
	if appErr != nil {
		return fmt.Errorf("load team: %s", appErr.Error())
	}
	if team == nil || team.Name == "" {
		return fmt.Errorf("team is unavailable")
	}
	creator, appErr := p.API.GetUser(job.CreatedBy)
	if appErr != nil {
		return fmt.Errorf("load sync creator: %s", appErr.Error())
	}
	if creator == nil || creator.Username == "" {
		return fmt.Errorf("sync creator is unavailable")
	}
	dmChannelID, err := p.googleGroupsDMChannel(userID)
	if err != nil {
		return err
	}
	siteURL, err := p.googleGroupsSiteURL()
	if err != nil {
		return err
	}
	var text, target string
	if job.ChannelID != "" {
		channel, channelErr := p.API.GetChannel(job.ChannelID)
		if channelErr != nil {
			return fmt.Errorf("load channel: %s", channelErr.Error())
		}
		if channel == nil || channel.Name == "" {
			return fmt.Errorf("channel is unavailable")
		}
		text = p.getConfiguration().GoogleGroupsSyncAddedDMText
		if strings.TrimSpace(text) == "" {
			text = defaultGoogleGroupsSyncAddedDMText
		}
		target = fmt.Sprintf("[~%s](%s/%s/channels/%s)", channel.Name, siteURL, team.Name, channel.Name)
	} else {
		text = p.getConfiguration().GoogleGroupsTeamSyncAddedDMText
		if strings.TrimSpace(text) == "" {
			text = defaultGoogleGroupsTeamSyncAddedDMText
		}
		target = googleGroupsTeamLink(team, siteURL)
	}
	if !strings.Contains(text, "{{group}}") {
		text += "\n\nGoogle Group: {{group}}"
	}
	text = strings.NewReplacer("{{channel}}", target, "{{team}}", target, "{{creator}}", "@"+creator.Username, "{{group}}", job.GroupEmail).Replace(text)
	return p.postGoogleGroupsDM(dmChannelID, text)
}

// sendGoogleGroupsDM posts a non-ephemeral bot direct message.
func (p *Plugin) sendGoogleGroupsDM(userID, text string) error {
	channelID, err := p.googleGroupsDMChannel(userID)
	if err != nil {
		return err
	}
	return p.postGoogleGroupsDM(channelID, text)
}

func (p *Plugin) googleGroupsDMChannel(userID string) (string, error) {
	if p.pluginBot.UserId == "" {
		return "", fmt.Errorf("Google Groups bot is unavailable")
	}
	dm, appErr := p.API.GetDirectChannel(p.pluginBot.UserId, userID)
	if appErr != nil {
		return "", fmt.Errorf("open direct channel: %s", appErr.Error())
	}
	if dm == nil || dm.Id == "" {
		return "", fmt.Errorf("direct channel is unavailable")
	}
	return dm.Id, nil
}

func (p *Plugin) postGoogleGroupsDM(channelID, text string) error {
	if _, appErr := p.API.CreatePost(&model.Post{UserId: p.pluginBot.UserId, ChannelId: channelID, Message: text}); appErr != nil {
		return fmt.Errorf("send direct message: %s", appErr.Error())
	}
	return nil
}

func (p *Plugin) googleGroupsSiteURL() (string, error) {
	siteURL := ""
	config := p.API.GetConfig()
	if config != nil && config.ServiceSettings.SiteURL != nil {
		siteURL = strings.TrimRight(*config.ServiceSettings.SiteURL, "/")
	}
	if siteURL != "" {
		parsed, err := url.Parse(siteURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
			parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return "", fmt.Errorf("SiteURL must be an absolute HTTP(S) URL without credentials, query, or fragment")
		}
	}
	return siteURL, nil
}

func googleGroupsTeamLink(team *model.Team, siteURL string) string {
	name := team.DisplayName
	if name == "" {
		name = team.Name
	}
	name = strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]", "\n", " ", "\r", " ").Replace(name)
	return fmt.Sprintf("[%s](%s/%s)", name, siteURL, team.Name)
}
