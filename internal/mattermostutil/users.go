package mattermostutil

import (
	"fmt"
	"net/mail"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

const BannedAuthDataPrefix = "banned-"

type userLookup interface {
	GetUserByUsername(string) (*model.User, *model.AppError)
}

func LookupMention(api userLookup, reference string) (*model.User, error) {
	if !strings.HasPrefix(reference, "@") {
		return nil, fmt.Errorf("Mattermost user reference %q must start with @", reference)
	}
	username := strings.TrimPrefix(reference, "@")
	if username == "" {
		return nil, fmt.Errorf("Mattermost user reference %q has no username", reference)
	}
	user, err := api.GetUserByUsername(username)
	if err != nil {
		return nil, fmt.Errorf("get Mattermost user %q: %s", username, err.Error())
	}
	if user == nil {
		return nil, fmt.Errorf("Mattermost user %q was not found", username)
	}
	return user, nil
}

func ValidateFysiksektionenEmail(email string) error {
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email {
		return fmt.Errorf("Invalid e-mail address %q. Use a fysiksektionen.se-address such as name@fysiksektionen.se.", email)
	}
	if !strings.HasSuffix(strings.ToLower(email), "@fysiksektionen.se") {
		return fmt.Errorf("Invalid @fysiksektionen.se address %q. Include the @fysiksektionen.se suffix, for example name@fysiksektionen.se.", email)
	}
	return nil
}

func FirstError(current, candidate error) error {
	if current != nil {
		return current
	}
	return candidate
}
