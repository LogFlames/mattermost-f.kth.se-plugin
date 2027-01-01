package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/googlehttp"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mattermostutil"
	"github.com/mattermost/mattermost/server/public/model"
)

const googleDirectoryURL = "https://admin.googleapis.com/admin/directory/v1"

type googleDirectoryUser struct {
	ID           string `json:"id"`
	PrimaryEmail string `json:"primaryEmail"`
	Name         struct {
		GivenName  string `json:"givenName"`
		FamilyName string `json:"familyName"`
	} `json:"name"`
}

type googleOrgUnit struct {
	Name string `json:"name"`
	Path string `json:"orgUnitPath"`
}

var (
	googleOrgUnitFPattern          = regexp.MustCompile(`(?i)^/?Teknologer[^/]*/Teknologer i F-(?:[øo0])(?:[^/]*)$`)
	googleOrgUnitXXPattern         = regexp.MustCompile(`(?i)^/?Teknologer[^/]*/Teknologer i F-([0-9]+)(?:[^/]*)$`)
	googleOrgUnitNumericKeyPattern = regexp.MustCompile(`(?i)^f([0-9]+)$`)
	keycloakAuthDataPattern        = regexp.MustCompile(`^keycloak[0-9]+$`)
)

const (
	keycloakMigrationGoogleServiceAccountKey = "KeycloakMigrationGoogleServiceAccountKey"
)

func (p *Plugin) googleServiceAccountKey(keyName string) (string, error) {
	configuration := p.getConfiguration()
	switch keyName {
	case keycloakMigrationGoogleServiceAccountKey:
		return configuration.KeycloakMigrationGoogleServiceAccountKey, nil
	default:
		return "", fmt.Errorf("unknown Google service account setting %q", keyName)
	}
}

func (p *Plugin) googleRequest(serviceAccountKeyName, adminEmail, method, endpoint string, payload interface{}, result interface{}) error {
	additionalScopes := []string{
		"https://www.googleapis.com/auth/admin.directory.user.readonly",
		"https://www.googleapis.com/auth/admin.directory.user",
		"https://www.googleapis.com/auth/admin.directory.orgunit.readonly",
	}
	return p.googleRequestWithScopes(serviceAccountKeyName, adminEmail, method, endpoint, payload, result, additionalScopes...)
}

func (p *Plugin) googleRequestWithScopes(serviceAccountKeyName, adminEmail, method, endpoint string, payload interface{}, result interface{}, scopes ...string) error {
	serviceAccountKey, err := p.googleServiceAccountKey(serviceAccountKeyName)
	if err != nil {
		return err
	}
	return googlehttp.Request(serviceAccountKey, adminEmail, method, endpoint, payload, result, scopes)
}

func (p *Plugin) getGoogleUser(serviceAccountKeyName, adminEmail, email string) (*googleDirectoryUser, error) {
	var user googleDirectoryUser
	err := p.googleRequest(serviceAccountKeyName, adminEmail, http.MethodGet, googleDirectoryURL+"/users/"+url.PathEscape(email), nil, &user)
	if err != nil {
		return nil, fmt.Errorf("get Google account %q: %w", email, err)
	}
	return &user, nil
}

func (p *Plugin) createGoogleUser(serviceAccountKeyName, adminEmail, email, firstName, lastName, orgUnit, password string, alternativeEmails ...string) (*googleDirectoryUser, error) {
	if err := validateFysiksektionenEmail(email); err != nil {
		return nil, err
	}
	if _, err := p.getGoogleUser(serviceAccountKeyName, adminEmail, email); err == nil {
		return nil, fmt.Errorf("Google account conflict: %q already exists", email)
	} else {
		var apiErr *googlehttp.APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
			return nil, fmt.Errorf("check Google account conflict: %w", err)
		}
	}
	payload := map[string]interface{}{
		"primaryEmail": email, "name": map[string]string{"givenName": firstName, "familyName": lastName},
		"changePasswordAtNextLogin": password != "",
	}
	if password != "" {
		payload["password"] = password
	}
	if orgUnit != "" {
		payload["orgUnitPath"] = orgUnit
	}
	if alternativeEmail := alternativeGoogleEmail(email, alternativeEmails...); alternativeEmail != "" {
		payload["emails"] = []map[string]interface{}{{
			"address": alternativeEmail,
			"type":    "other",
		}}
	}
	var user googleDirectoryUser
	if err := p.googleRequest(serviceAccountKeyName, adminEmail, http.MethodPost, googleDirectoryURL+"/users", payload, &user); err != nil {
		return nil, fmt.Errorf("create Google account: %w", err)
	}
	return &user, nil
}

func alternativeGoogleEmail(primaryEmail string, alternativeEmails ...string) string {
	for _, email := range alternativeEmails {
		email = strings.TrimSpace(email)
		if email != "" && !strings.EqualFold(email, primaryEmail) {
			return email
		}
	}
	return ""
}

func (p *Plugin) updateGoogleUserAlternativeEmail(serviceAccountKeyName, adminEmail, userID, alternativeEmail string) error {
	alternativeEmail = strings.TrimSpace(alternativeEmail)
	if alternativeEmail == "" {
		return nil
	}
	payload := map[string]interface{}{
		"emails": []map[string]interface{}{{
			"address": alternativeEmail,
			"type":    "other",
		}},
	}
	if err := p.googleRequest(serviceAccountKeyName, adminEmail, http.MethodPatch, googleDirectoryURL+"/users/"+url.PathEscape(userID), payload, nil); err != nil {
		return fmt.Errorf("update Google account alternative email: %w", err)
	}
	return nil
}

func (p *Plugin) listGoogleOrgUnits(serviceAccountKeyName, adminEmail string) ([]string, error) {
	var units []string
	pageToken := ""
	for {
		query := url.Values{"type": {"all"}}
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		var response struct {
			OrganizationUnits []googleOrgUnit `json:"organizationUnits"`
			NextPageToken     string          `json:"nextPageToken"`
		}
		endpoint := googleDirectoryURL + "/customer/my_customer/orgunits?" + query.Encode()
		if err := p.googleRequest(serviceAccountKeyName, adminEmail, http.MethodGet, endpoint, nil, &response); err != nil {
			return nil, fmt.Errorf("list Google org units: %w", err)
		}
		for _, unit := range response.OrganizationUnits {
			units = append(units, unit.Path)
		}
		if response.NextPageToken == "" {
			break
		}
		pageToken = response.NextPageToken
	}
	return units, nil
}

func (p *Plugin) resolveGoogleOrgUnit(serviceAccountKeyName, adminEmail, requested string) (string, error) {
	units, err := p.listGoogleOrgUnits(serviceAccountKeyName, adminEmail)
	if err != nil {
		return "", err
	}
	return resolveGoogleOrgUnitKey(units, "kth", requested)
}

func resolveGoogleOrgUnitKey(units []string, category, requested string) (string, error) {
	if requested == "" {
		return "", nil
	}

	if strings.EqualFold(category, "external") {
		externalKeys := map[string]string{
			"alumner":  "Alumner",
			"external": "Icke-teknologer",
			"utility":  "Utility-konton",
		}
		leaf, ok := externalKeys[strings.ToLower(requested)]
		if !ok {
			return "", fmt.Errorf("Google organization unit key %q was not found. Note that create-external only accepts keys external, alumner and utility.", requested)
		}
		var match string
		for _, unit := range units {
			if strings.EqualFold(unitLeaf(unit), leaf) {
				if match != "" {
					return "", fmt.Errorf("Google organization unit key %q is ambiguous", requested)
				}
				match = unit
			}
		}
		if match == "" {
			return "", fmt.Errorf("Google organization unit key %q was not found", requested)
		}
		return match, nil
	}

	key := strings.ToLower(strings.ReplaceAll(requested, "-", ""))
	var keyAlias string
	switch key {
	case "fo", "f0", "fø":
		keyAlias = "f"
	}
	if match := googleOrgUnitNumericKeyPattern.FindStringSubmatch(key); len(match) == 2 {
		if match[1] != "0" {
			keyAlias = "f" + match[1]
		}
	}
	if keyAlias == "" {
		return "", fmt.Errorf("Google organization unit key %q was not found. Note that create-kth only accepts keys f-XX, f-0 or f-Ø.", requested)
	}

	var match string
	for _, unit := range units {
		path := strings.Trim(unit, "/")
		if keyAlias == "f" {
			if googleOrgUnitFPattern.MatchString(path) {
				if match != "" {
					return "", fmt.Errorf("Google organization unit key %q is ambiguous", requested)
				}
				match = unit
			}
			continue
		}
		matchAlias := googleOrgUnitXXPattern.FindStringSubmatch(path)
		if len(matchAlias) == 2 && strings.EqualFold("f"+matchAlias[1], keyAlias) {
			if match != "" {
				return "", fmt.Errorf("Google organization unit key %q is ambiguous", requested)
			}
			match = unit
		}
	}
	if match == "" {
		return "", fmt.Errorf("Google organization unit key %q was not found", requested)
	}
	return match, nil
}

// googleOrgUnitOption is an org-unit key with the unit it resolves to, if any.
type googleOrgUnitOption struct {
	Key      string `json:"key"`
	Unit     string `json:"label"`
	Category string `json:"category"`
}

// googleOrgUnitOptions lists the available org-unit keys; category is "kth"
// for create-kth keys and "external" for create-external keys.
func googleOrgUnitOptions(units []string) []googleOrgUnitOption {
	options := []googleOrgUnitOption{}
	for _, key := range googleOrgUnitKeys(units) {
		option := googleOrgUnitOption{Key: key, Category: "kth"}
		if key == "alumner" || key == "external" || key == "utility" {
			option.Category = "external"
		}
		if unit, err := resolveGoogleOrgUnitKey(units, option.Category, key); err == nil {
			option.Unit = unit
		}
		options = append(options, option)
	}
	return options
}

func unitLeaf(unit string) string {
	unit = strings.Trim(unit, "/")
	if index := strings.LastIndex(unit, "/"); index >= 0 {
		return unit[index+1:]
	}
	return unit
}

func googleOrgUnitKeys(units []string) []string {
	keys := make([]string, 0)
	external := []struct {
		key  string
		leaf string
	}{
		{"alumner", "Alumner"},
		{"external", "Icke-teknologer"},
		{"utility", "Utility-konton"},
	}
	for _, candidate := range external {
		for _, unit := range units {
			if strings.EqualFold(unitLeaf(unit), candidate.leaf) {
				keys = append(keys, candidate.key)
				break
			}
		}
	}
	if _, err := resolveGoogleOrgUnitKey(units, "kth", "f-ø"); err == nil {
		keys = append(keys, "f-ø")
	}
	seen := make(map[string]bool)
	for _, unit := range units {
		match := googleOrgUnitXXPattern.FindStringSubmatch(strings.Trim(unit, "/"))
		if len(match) == 2 {
			key := "f-" + match[1]
			if !seen[key] {
				keys = append(keys, key)
				seen[key] = true
			}
		}
	}
	return keys
}

func randomPassword(length int) (string, error) {
	if length < 4 {
		length = 4
	}

	const (
		upper   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
		lower   = "abcdefghijkmnopqrstuvwxyz"
		digits  = "23456789"
		symbols = "!@#$%^&*"
	)

	groups := []string{upper, lower, digits, symbols}
	alphabet := upper + lower + digits + symbols
	password := make([]byte, length)
	index := func(size int) (int, error) {
		value, err := rand.Int(rand.Reader, big.NewInt(int64(size)))
		if err != nil {
			return 0, fmt.Errorf("generate temporary password: %w", err)
		}
		return int(value.Int64()), nil
	}
	for i := range password {
		position, err := index(len(alphabet))
		if err != nil {
			return "", err
		}
		password[i] = alphabet[position]
	}
	for i, group := range groups {
		position, err := index(len(group))
		if err != nil {
			return "", err
		}
		password[i] = group[position]
	}
	for i := len(password) - 1; i > 0; i-- {
		j, err := index(i + 1)
		if err != nil {
			return "", err
		}
		password[i], password[j] = password[j], password[i]
	}
	return string(password), nil
}

func (p *Plugin) migrationMattermostUser(reference string) (*model.User, error) {
	return mattermostutil.LookupMention(p.API, reference)
}

func (p *Plugin) activeMigrationMattermostUser(reference string) (*model.User, error) {
	user, err := p.migrationMattermostUser(reference)
	if err != nil {
		return nil, err
	}
	if user.DeleteAt != 0 {
		return nil, keycloakPrecondition("deactivated Mattermost accounts cannot be migrated or unmigrated")
	}
	return user, nil
}

func (p *Plugin) updateMattermostIdentity(user *model.User, authService, authData string) error {
	userAuth := &model.UserAuth{AuthService: authService, AuthData: model.NewPointer(authData)}
	if _, appErr := p.API.UpdateUserAuth(user.Id, userAuth); appErr != nil {
		return fmt.Errorf("update Mattermost authentication data: %s", appErr.Error())
	}
	return nil
}
