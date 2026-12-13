package main

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

var currentInfoDate = regexp.MustCompile(`^(\d{2}-\d{2}-\d{4}|\d{4}-\d{2}-\d{2})(?:\s+(daily|weekly|both))?$`)

type currentInfoDateRule struct {
	date    time.Time
	cadence string
}

type currentInfo struct {
	rules   []currentInfoDateRule
	title   string
	text    string
	postID  string
	context string
}

func parseCurrentInfo(message, siteURL string, location *time.Location) (currentInfo, error) {
	var item currentInfo
	lines := strings.Split(strings.ReplaceAll(message, "\r\n", "\n"), "\n")
	i := 0
	for i < len(lines) {
		line := strings.TrimSpace(lines[i])
		match := currentInfoDate.FindStringSubmatch(line)
		if match == nil {
			break
		}
		layout := "02-01-2006"
		if len(strings.Split(match[1], "-")[0]) == 4 {
			layout = "2006-01-02"
		}
		date, err := time.ParseInLocation(layout, match[1], location)
		if err != nil {
			return item, fmt.Errorf("invalid date on line %d", i+1)
		}
		cadence := match[2]
		if cadence == "" {
			cadence = "both"
		}
		item.rules = append(item.rules, currentInfoDateRule{date: date, cadence: cadence})
		i++
	}
	if len(item.rules) == 0 {
		return item, fmt.Errorf("start the item with a date and optional daily, weekly, or both")
	}
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i == len(lines) {
		return item, fmt.Errorf("item must have a title or a post link")
	}
	first := strings.TrimSpace(lines[i])
	remaining := strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
	if strings.HasPrefix(first, "http://") || strings.HasPrefix(first, "https://") {
		postID, err := localPostID(first, siteURL)
		if err != nil {
			return item, err
		}
		item.postID, item.context = postID, remaining
	} else {
		item.title, item.text = first, remaining
		if item.text == "" {
			return item, fmt.Errorf("text is required after the title")
		}
	}
	return item, nil
}

func localPostID(raw, siteURL string) (string, error) {
	target, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid post link")
	}
	site, err := url.Parse(siteURL)
	if err != nil || site.Host == "" || target.Scheme != site.Scheme || target.Host != site.Host ||
		target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return "", fmt.Errorf("post link must point to this Mattermost site")
	}
	base := strings.TrimRight(site.EscapedPath(), "/")
	if !strings.HasPrefix(target.EscapedPath(), base+"/") {
		return "", fmt.Errorf("post link must point to this Mattermost site")
	}
	parts := strings.Split(strings.TrimPrefix(target.EscapedPath(), base+"/"), "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] != "pl" || !validPostID(parts[2]) {
		return "", fmt.Errorf("post link must use the team permalink format")
	}
	return parts[2], nil
}

func validPostID(id string) bool {
	return model.IsValidId(id)
}

func (item currentInfo) matches(cadence string, publication time.Time) bool {
	year, month, day := publication.Date()
	today := time.Date(year, month, day, 0, 0, 0, 0, publication.Location())
	monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	for _, rule := range item.rules {
		if rule.cadence != "both" && rule.cadence != cadence {
			continue
		}
		if cadence == "daily" && rule.date.Equal(today) {
			return true
		}
		if cadence == "weekly" && !rule.date.Before(monday) && rule.date.Before(monday.AddDate(0, 0, 7)) {
			return true
		}
	}
	return false
}
