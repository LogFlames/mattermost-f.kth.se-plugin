package channelselector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/gorilla/websocket"
	"github.com/mattermost/mattermost/server/public/model"
)

func (p *Feature) startWorker() error {
	p.configLock.Lock()
	p.wake = make(chan struct{}, 1)
	p.configLock.Unlock()
	p.worker = worker.Start(context.Background(), func(ctx context.Context) {
		p.run(ctx)
	})
	return nil
}

const (
	// reconcileInterval is the longest time between snapshot comparisons, so
	// continuous traffic cannot postpone recovery indefinitely. It also
	// bounds how soon failed work is retried.
	reconcileInterval = time.Minute
	// startupGracePeriod is how long connection failures are retried quietly,
	// covering a server that is still starting.
	startupGracePeriod = 45 * time.Second
)

func (p *Feature) run(ctx context.Context) {
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		p.maintainRoleStream(ctx)
	}()
	defer func() { <-streamDone }()
	var initialRoles map[string]bool
	var lastReconcile time.Time
	ticker := time.NewTicker(reconcileInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if p.getConfiguration().Enabled {
			p.runPass(&initialRoles, &lastReconcile)
		} else {
			// Re-enabling reconciles net changes, so nothing is kept meanwhile.
			p.reconcileNeeded.Store(true)
			p.discardEvents()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-p.wake:
			if _, ok := worker.Wait(ctx, nil, p.batchDelay); !ok {
				return
			}
		}
	}
}

// maintainRoleStream keeps the WebSocket connection used for the selector
// bot's role changes alive, independently of queue processing.
func (p *Feature) maintainRoleStream(ctx context.Context) {
	var failingSince time.Time
	for ctx.Err() == nil {
		if p.getConfiguration().Enabled {
			err := p.listen(ctx)
			if err == nil {
				failingSince = time.Time{}
				continue
			}
			// The server may not accept connections yet during startup, so
			// only report failures that persist.
			if failingSince.IsZero() {
				failingSince = time.Now()
			}
			if ctx.Err() == nil && time.Since(failingSince) >= startupGracePeriod {
				p.reportError(p.definition.Name+" event connection failed", "error", err)
			}
		} else {
			failingSince = time.Time{}
		}
		if _, ok := worker.Wait(ctx, nil, 10*time.Second); !ok {
			return
		}
	}
}

func (p *Feature) websocketURL() (string, error) {
	config := p.api.GetConfig()
	if config == nil || config.ServiceSettings.SiteURL == nil {
		return "", errors.New("Mattermost SiteURL is required")
	}
	u, err := url.Parse(strings.TrimRight(*config.ServiceSettings.SiteURL, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("Mattermost SiteURL must be an absolute URL without credentials, query, or fragment")
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		ip := net.ParseIP(u.Hostname())
		if u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("Mattermost SiteURL must use HTTPS except on loopback")
		}
		u.Scheme = "ws"
	default:
		return "", errors.New("Mattermost SiteURL must use HTTP or HTTPS")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func (p *Feature) listen(ctx context.Context) error {
	endpoint, err := p.websocketURL()
	if err != nil {
		return err
	}
	user, appErr := p.api.GetUser(p.botID)
	if appErr != nil {
		return appErr
	}
	if user == nil || !user.IsBot || user.DeleteAt != 0 {
		return errors.New("notification bot is unavailable")
	}
	session := &model.Session{UserId: user.Id, Roles: user.GetRawRoles(), ExpiresAt: time.Now().Add(10 * time.Minute).UnixMilli()}
	session.AddProp(model.SessionPropIsBot, model.SessionPropIsBotValue)
	session, appErr = p.api.CreateSession(session)
	if appErr != nil {
		return appErr
	}
	if session == nil || session.Id == "" {
		return errors.New("notification bot session is incomplete")
	}
	defer func() {
		if err := p.api.RevokeSession(session.Id); err != nil {
			p.reportError("Could not revoke notification bot session", "error", err)
		}
	}()
	if session.Token == "" {
		return errors.New("notification bot session has no token")
	}
	conn, _, err := websocket.DefaultDialer.Dial(endpoint+"/api/v4/websocket", nil)
	if err != nil {
		return fmt.Errorf("connect notification bot WebSocket: %w", err)
	}
	defer conn.Close()
	if err := conn.WriteJSON(&model.WebSocketRequest{
		Seq: 1, Action: string(model.WebsocketAuthenticationChallenge),
		Data: map[string]any{"token": session.Token},
	}); err != nil {
		return fmt.Errorf("authenticate notification bot WebSocket: %w", err)
	}
	readerErrors := make(chan error, 1)
	authenticated := make(chan struct{}, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				if ctx.Err() == nil {
					readerErrors <- fmt.Errorf("channel selector WebSocket closed: %w", err)
				}
				return
			}
			event, jsonErr := model.WebSocketEventFromJSON(bytes.NewReader(raw))
			if jsonErr == nil && event.IsValid() {
				if event.EventType() == model.WebsocketEventChannelMemberUpdated && p.getConfiguration().Enabled {
					if err := p.recordEvent(event); err != nil {
						readerErrors <- err
						return
					}
					p.signal()
				}
			} else {
				var response model.WebSocketResponse
				if err := json.Unmarshal(raw, &response); err != nil {
					readerErrors <- fmt.Errorf("decode channel selector WebSocket response: %w", err)
					return
				}
				if response.Status != model.StatusOk {
					readerErrors <- errors.New("channel selector WebSocket authentication failed")
					return
				}
				select {
				case authenticated <- struct{}{}:
				default:
				}
			}
		}
	}()
	defer func() {
		conn.Close()
		<-readerDone
	}()
	renew := time.NewTimer(9 * time.Minute)
	defer renew.Stop()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	authTimeout := time.NewTimer(15 * time.Second)
	defer authTimeout.Stop()
	select {
	case <-ctx.Done():
		return nil
	case err := <-readerErrors:
		return err
	case <-authTimeout.C:
		return errors.New("channel selector WebSocket authentication timed out")
	case <-authenticated:
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-renew.C:
			return nil
		case <-ticker.C:
			if !p.getConfiguration().Enabled {
				return nil
			}
		case err := <-readerErrors:
			return err
		}
	}
}

func (p *Feature) runPass(initialRoles *map[string]bool, lastReconcile *time.Time) {
	index, appErr := p.api.KVGet(p.definition.IndexKey)
	if appErr != nil {
		p.reportError("Could not read "+p.definition.Name+" channel index", "error", appErr)
		return
	}
	if index == nil {
		if *initialRoles == nil {
			roles, err := p.initialRoles()
			if err != nil {
				p.reportError("Could not load initial "+p.definition.Name+" roles", "error", err)
				return
			}
			*initialRoles = roles
		}
		*lastReconcile = time.Now()
		if err := p.reconcileWithInitialRoles(*initialRoles); err != nil {
			p.reportError("Could not reconcile "+p.definition.Name+" channels", "error", err)
			return
		}
		*initialRoles = nil
	}
	if err := p.processEvents(); err != nil {
		p.reportError("Could not process "+p.definition.Name+" events", "error", err)
	}
	if p.reconcileNeeded.Swap(false) || lastReconcile.IsZero() || time.Since(*lastReconcile) >= reconcileInterval {
		*lastReconcile = time.Now()
		if err := p.reconcileWithInitialRoles(nil); err != nil {
			p.reportError("Could not reconcile "+p.definition.Name+" channels", "error", err)
		}
	}
}

func (p *Feature) initialRoles() (map[string]bool, error) {
	teams, appErr := p.api.GetTeamsForUser(p.botID)
	if appErr != nil {
		return nil, appErr
	}
	roles := make(map[string]bool)
	for _, team := range teams {
		for page := 0; ; page++ {
			members, err := p.api.GetChannelMembersForUser(team.Id, p.botID, page, pageSize)
			if err != nil {
				return nil, err
			}
			for _, member := range members {
				roles[member.ChannelId] = member.SchemeAdmin
			}
			if len(members) < pageSize {
				break
			}
		}
	}
	return roles, nil
}
