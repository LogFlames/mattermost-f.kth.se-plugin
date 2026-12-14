package main

import (
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const feedbackProperty = "fysik_digest_current_feedback"

func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	p.wakeForCurrentInfo(post)
}

func (p *Plugin) MessageHasBeenUpdated(_ *plugin.Context, post, _ *model.Post) {
	p.wakeForCurrentInfo(post)
}

func (p *Plugin) MessageHasBeenDeleted(_ *plugin.Context, post *model.Post) {
	p.wakeForCurrentInfo(post)
}

func (p *Plugin) wakeForCurrentInfo(post *model.Post) {
	config, botID := p.snapshot()
	swedishBotID, englishBotID := p.publicationBots()
	if !config.Enabled || post == nil || post.ChannelId != config.CurrentChannel ||
		post.UserId == botID || post.UserId == swedishBotID || post.UserId == englishBotID || post.RootId != "" {
		return
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.wake != nil {
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
}

func (p *Plugin) currentInfoFeedback(post *model.Post, item currentInfo, parseErr error, _ string, now time.Time) error {
	config, _ := p.snapshot()
	botID, _ := p.publicationBots()
	if botID == "" {
		return fmt.Errorf("Swedish digest bot is unavailable")
	}
	if !config.Enabled || config.CurrentChannel != post.ChannelId {
		return fmt.Errorf("digest disabled or current-information channel changed")
	}
	message := "**Dagblad interpretation**\n"
	if parseErr != nil {
		message += "Invalid item (skipped): " + digestPlainText(parseErr.Error())
	} else {
		if item.postID != "" {
			message += "\n- Linked post ID: `" + item.postID + "`"
			linked, linkErr := p.API.GetPost(item.postID)
			if linkErr != nil || linked == nil || linked.DeleteAt != 0 {
				message += "\n- Linked post is unavailable."
			} else {
				message += "\n- The linked post provides the title and description when the digest is generated."
				if linked.ChannelId == config.CurrentChannel {
					message += "\n- The linked post is in this private channel, so its link may not be reachable by all readers."
				}
			}
			if item.context != "" {
				message += "\n- Editorial context: " + digestPlainText(item.context)
			}
		} else {
			message += "\n- Title: " + digestPlainText(item.title) + "\n- Text: " + digestPlainText(item.text)
		}
		dailyHour, dailyMinute, _ := parseDigestTime(config.DailyTime, defaultDailyDigestTime)
		weeklyHour, weeklyMinute, _ := parseDigestTime(config.WeeklyTime, defaultWeeklyDigestTime)
		weeklyDay, _ := parseDigestWeekday(config.WeeklyDay)
		message += "\n- Scheduled dates:"
		for _, rule := range item.rules {
			daily := rule.date
			weekly := rule.date.AddDate(0, 0, -((int(rule.date.Weekday()) - int(weeklyDay) + 7) % 7))
			dailyAt := time.Date(daily.Year(), daily.Month(), daily.Day(), dailyHour, dailyMinute, 0, 0, now.Location())
			weeklyAt := time.Date(weekly.Year(), weekly.Month(), weekly.Day(), weeklyHour, weeklyMinute, 0, 0, now.Location())
			if (rule.cadence == "daily" || rule.cadence == "both") && !dailyAt.Before(now) {
				message += "\n  - Daily: " + daily.Format("2006-01-02") + " at " + dailyAt.Format("15:04")
			}
			if (rule.cadence == "weekly" || rule.cadence == "both") && !weeklyAt.Before(now) {
				message += "\n  - Weekly: " + weekly.Format("2006-01-02") + " at " + weeklyAt.Format("15:04")
			}
		}
		message += "\n\nItems are included only if the AI judges them current or uncertain."
	}
	if utf8.RuneCountInString(message) > model.PostMessageMaxRunesV1 {
		return fmt.Errorf("current-information feedback for %s exceeds the Mattermost post limit; shorten the item", post.Id)
	}
	thread, appErr := p.API.GetPostThread(post.Id)
	if appErr != nil || thread == nil {
		return fmt.Errorf("load current-information thread %s: %v", post.Id, appErr)
	}
	for _, reply := range thread.Posts {
		if reply != nil && reply.UserId == botID && reply.RootId == post.Id && reply.GetProp(feedbackProperty) == post.Id {
			if reply.Message == message {
				return nil
			}
			if config, _ := p.snapshot(); !config.Enabled || config.CurrentChannel != post.ChannelId {
				return fmt.Errorf("digest disabled or current-information channel changed")
			}
			reply.Message = message
			if _, err := p.API.UpdatePost(reply); err != nil {
				return fmt.Errorf("update current-information feedback for %s: %w", post.Id, err)
			}
			return nil
		}
	}
	reply := &model.Post{UserId: botID, ChannelId: post.ChannelId, RootId: post.Id, Message: message}
	reply.AddProp(feedbackProperty, post.Id)
	if config, _ := p.snapshot(); !config.Enabled || config.CurrentChannel != post.ChannelId {
		return fmt.Errorf("digest disabled or current-information channel changed")
	}
	if _, err := p.API.CreatePost(reply); err != nil {
		return fmt.Errorf("post current-information feedback for %s: %w", post.Id, err)
	}
	return nil
}
