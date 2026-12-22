package migrationnotice

import (
	"fmt"
	"strings"
)

func LoginInstructions(googleCreationMethod string, keepKeycloakLogin bool, account string) string {
	if keepKeycloakLogin {
		return "Although a Google account has been created for you, you should continue signing in to Mattermost through the 'International Student' sign-in."
	}
	switch googleCreationMethod {
	case "create-external":
		return fmt.Sprintf("To sign in to Mattermost, first log-in to %s at accounts.google.com with your temporary password, then use the KTH button in Mattermost with your @fysiksektionen.se account.", account)
	case "create-kth":
		return "To sign in to Mattermost, select the KTH button and sign in with your KTH account."
	default:
		return "To sign in to Mattermost, use the @fysiksektionen.se-account associated with your Mattermost account."
	}
}

func Render(text, username, account, password, googleCreationMethod string, keepKeycloakLogin bool) string {
	loginInstructions := LoginInstructions(googleCreationMethod, keepKeycloakLogin, account)
	if !strings.Contains(text, "{{login_instructions}}") && !strings.Contains(text, "{{login_method}}") {
		text += loginInstructions
	}
	replacer := strings.NewReplacer(
		"{{username}}", username,
		"{{account}}", account,
		"{{password}}", password,
		"{{login_instructions}}", loginInstructions,
	)
	return replacer.Replace(text)
}
