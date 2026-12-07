package main

import "github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"

func (p *Plugin) reportError(message string, fields ...any) {
	p.reporter.Error(p.API, p.pluginBot.UserId, p.getConfiguration().ErrorChannelID, message, fields...)
}

func (p *Plugin) audit(message string) {
	if !reporting.AuditLevelEnabled(p.getConfiguration().AuditLevel) {
		return
	}
	if err := reporting.Audit(p.API, p.pluginBot.UserId, p.getConfiguration().AuditChannelID, message); err != nil {
		p.reportError("Could not write message utilities audit", "error", err)
	}
}
