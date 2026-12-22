package main

import "github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"

func (p *Plugin) reportError(message string, fields ...any) {
	p.reporter.Error(p.API, p.pluginBot.UserId, p.getConfiguration().ErrorChannelID, message, fields...)
}

func (p *Plugin) audit(message string) {
	config := p.getConfiguration()
	if err := reporting.AuditAll(p.API, p.pluginBot.UserId, config.AuditLevel, config.AuditChannelID, message); err != nil {
		p.reportError("Could not write default channels audit", "error", err)
	}
}
