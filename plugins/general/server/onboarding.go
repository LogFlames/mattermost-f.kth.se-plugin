package main

import "github.com/mattermost/mattermost/server/public/model"

var onboardingAuthServices = map[string]string{
	"email":     "",
	"ldap":      model.UserAuthServiceLdap,
	"saml":      model.UserAuthServiceSaml,
	"openid":    model.ServiceOpenid,
	"gitlab":    model.ServiceGitlab,
	"google":    model.ServiceGoogle,
	"office365": model.ServiceOffice365,
}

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
