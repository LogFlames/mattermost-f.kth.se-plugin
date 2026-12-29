package main

import (
	"fmt"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
)

const (
	auditNone  = "none"
	auditLarge = "large"
	auditSyncs = "syncs"
	auditUsers = "users"
	auditAll   = "all"
)

func (p *Plugin) auditAt(level string, message string) {
	configured := p.getConfiguration().AuditLevel
	if configured == "" || configured == auditNone {
		return
	}
	switch level {
	case auditLarge:
	case auditSyncs:
		if configured == auditLarge {
			return
		}
	case auditUsers:
		if configured == auditLarge || configured == auditSyncs {
			return
		}
	case auditAll:
		if configured != "" && configured != auditAll {
			return
		}
	default:
		p.reportError("Invalid Google Groups audit event level", "level", level)
		return
	}
	p.audit(message)
}

func (p *Plugin) auditConfirmation(plan googleGroupConfirmation, outcome string) {
	level := auditUsers
	if plan.Action == "sync_add" || plan.Action == "sync_remove" {
		level = auditSyncs
	}
	if plan.MemberCount > p.getConfiguration().GoogleGroupChannelTeamAdminThreshold {
		level = auditLarge
	}
	if plan.ScheduledJob != nil {
		level = teamRemovalAuditLevel(*plan.ScheduledJob)
	} else if plan.Action == "team_removal_cancel" || plan.Action == "team_removal_include" {
		level = auditSyncs
	}
	message := fmt.Sprintf("Google Groups action `%s` %s by user `%s`: group `%s`, team `%s`, channel `%s`, member `%s`.", plan.Action, outcome, plan.UserID, plan.GroupEmail, plan.TeamID, plan.ChannelID, plan.MemberUserID)
	if plan.ScheduledJob != nil {
		message += fmt.Sprintf(" Scheduled removal `%s` of %s, exemptions: %s, date: `%s`, direct messages: %t.",
			plan.ScheduledJob.ID, teamRemovalSelectorLabel(*plan.ScheduledJob), teamRemovalExemptionLabels(plan.ScheduledJob.Exemptions), plan.ScheduledJob.Date, plan.ScheduledJob.DM)
	}
	if plan.ScheduledJobID != "" {
		message += fmt.Sprintf(" Scheduled removal `%s`.", plan.ScheduledJobID)
	}
	if len(plan.ScheduledTargets) > 0 {
		message += " Included users: " + teamRemovalTargetLabels(plan.ScheduledTargets) + "."
	}
	if plan.Action == "sync_now" {
		var groups []string
		size := 0
		for _, preview := range plan.SyncPreviews {
			group := strings.ReplaceAll(preview.GroupEmail, "`", "'")
			if size+len(group) > 4000 {
				break
			}
			groups = append(groups, "`"+group+"`")
			size += len(group) + 4
		}
		message += fmt.Sprintf(" Groups (%d): %s", len(plan.SyncPreviews), strings.Join(groups, ", "))
		if len(groups) < len(plan.SyncPreviews) {
			message += " (remaining groups omitted)"
		}
	}
	p.auditAt(level, message)
}

func (p *Plugin) auditUsergroupSyncConfigurationChanges(old, current []googleUsergroupSync) {
	key := func(sync googleUsergroupSync) string {
		return strings.ToLower(sync.Usergroup) + "\x00" + strings.ToLower(sync.GroupEmail)
	}
	before, after := make(map[string]bool, len(old)), make(map[string]bool, len(current))
	for _, sync := range old {
		before[key(sync)] = true
	}
	for _, sync := range current {
		after[key(sync)] = true
	}
	for _, sync := range old {
		if !after[key(sync)] {
			p.auditAt(auditSyncs, fmt.Sprintf("Google usergroup sync removed from configuration: usergroup `%s`, group `%s`.", sync.Usergroup, sync.GroupEmail))
		}
	}
	for _, sync := range current {
		if !before[key(sync)] {
			p.auditAt(auditSyncs, fmt.Sprintf("Google usergroup sync added to configuration: usergroup `%s`, group `%s`.", sync.Usergroup, sync.GroupEmail))
		}
	}
}

func (p *Plugin) reportError(message string, fields ...any) {
	p.reporter.Error(p.API, p.pluginBot.UserId, p.getConfiguration().ErrorChannelID, message, fields...)
}

func (p *Plugin) audit(message string) {
	if err := reporting.Audit(p.API, p.pluginBot.UserId, p.getConfiguration().AuditChannelID, message); err != nil {
		p.reportError("Could not write Google Groups audit", "error", err)
	}
}
