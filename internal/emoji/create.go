package emoji

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type Definition struct {
	Name     string
	Image    []byte
	Filename string
}

type CreationError struct {
	Name       string
	StatusCode int
	Cause      error
}

func (e *CreationError) Error() string {
	if e.StatusCode == 0 {
		if e.Cause != nil {
			return fmt.Sprintf("create emoji :%s: failed without an HTTP response: %v", e.Name, e.Cause)
		}
		return fmt.Sprintf("create emoji :%s: failed without an HTTP response", e.Name)
	}
	return fmt.Sprintf("create emoji :%s: failed (HTTP %d)", e.Name, e.StatusCode)
}

func (e *CreationError) Unwrap() error { return e.Cause }

// Ensure creates missing custom emoji as the given bot, leaving existing emoji unchanged.
func Ensure(ctx context.Context, api plugin.API, botID string, definitions []Definition) (result error) {
	var missing []Definition
	for _, definition := range definitions {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := model.IsValidEmojiName(definition.Name); err != nil {
			return fmt.Errorf("invalid emoji name: %w", err)
		}
		if len(definition.Image) == 0 || definition.Filename == "" {
			return fmt.Errorf("emoji :%s: requires an image and filename", definition.Name)
		}
		existing, appErr := api.GetEmojiByName(definition.Name)
		if appErr != nil {
			if appErr.StatusCode == http.StatusNotFound {
				missing = append(missing, definition)
				continue
			}
			return fmt.Errorf("look up emoji :%s:: %w", definition.Name, appErr)
		}
		if existing == nil {
			return fmt.Errorf("look up emoji :%s: returned no result", definition.Name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	endpoint, err := apiURL(api.GetConfig())
	if err != nil {
		return err
	}
	user, appErr := api.GetUser(botID)
	if appErr != nil {
		return fmt.Errorf("load emoji creator bot: %w", appErr)
	}
	if user == nil || !user.IsBot || user.DeleteAt != 0 {
		return errors.New("emoji creator bot is unavailable")
	}
	session := &model.Session{UserId: user.Id, Roles: user.GetRawRoles(), ExpiresAt: time.Now().Add(10 * time.Minute).UnixMilli()}
	session.AddProp(model.SessionPropIsBot, model.SessionPropIsBotValue)
	session, appErr = api.CreateSession(session)
	if appErr != nil {
		return fmt.Errorf("create emoji bot session: %w", appErr)
	}
	if session == nil || session.Id == "" {
		return errors.New("emoji bot session is incomplete")
	}
	defer func() {
		if appErr := api.RevokeSession(session.Id); appErr != nil {
			result = errors.Join(result, fmt.Errorf("revoke emoji bot session: %w", appErr))
		}
	}()
	if session.Token == "" {
		return errors.New("emoji bot session has no token")
	}
	client := model.NewAPIv4Client(endpoint)
	client.SetToken(session.Token)
	client.HTTPClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	for _, definition := range missing {
		created, response, createErr := client.CreateEmoji(ctx, &model.Emoji{Name: definition.Name, CreatorId: user.Id}, definition.Image, definition.Filename)
		if createErr == nil && created != nil {
			continue
		}
		// Another server may have created the same emoji concurrently.
		if existing, lookupErr := api.GetEmojiByName(definition.Name); lookupErr == nil && existing != nil {
			continue
		}
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		var cause error
		var urlErr *url.Error
		if status == 0 && errors.As(createErr, &urlErr) {
			cause = urlErr.Err
		}
		return &CreationError{Name: definition.Name, StatusCode: status, Cause: cause}
	}
	return nil
}

func apiURL(config *model.Config) (string, error) {
	if config == nil || config.ServiceSettings.SiteURL == nil {
		return "", errors.New("Mattermost SiteURL is required")
	}
	u, err := url.Parse(strings.TrimRight(*config.ServiceSettings.SiteURL, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("Mattermost SiteURL must be an absolute HTTP(S) URL without credentials, query, or fragment")
	}
	settings := config.ServiceSettings
	if settings.ListenAddress != nil && (settings.ConnectionSecurity == nil || *settings.ConnectionSecurity == model.ConnSecurityNone) {
		host, port, splitErr := net.SplitHostPort(*settings.ListenAddress)
		portNumber, portErr := strconv.Atoi(port)
		ip := net.ParseIP(host)
		if splitErr == nil && portErr == nil && portNumber > 0 && portNumber <= 65535 &&
			(host == "" || host == "localhost" || ip != nil && (ip.IsUnspecified() || ip.IsLoopback())) {
			loopback := "127.0.0.1"
			if ip != nil && ip.To4() == nil {
				loopback = "::1"
			}
			u.Scheme = "http"
			u.Host = net.JoinHostPort(loopback, port)
			return u.String(), nil
		}
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		if u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("Mattermost SiteURL must use HTTPS except on loopback")
		}
	}
	return u.String(), nil
}
