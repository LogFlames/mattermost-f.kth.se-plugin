package notificationfree

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

func (p *Feature) startWorker() error {
	lock, err := cluster.NewMutex(p.api, "notification_free_worker")
	if err != nil {
		return err
	}
	p.configLock.Lock()
	p.wake = make(chan struct{}, 1)
	p.configLock.Unlock()
	p.worker = worker.Start(context.Background(), func(ctx context.Context) {
		if err := lock.LockWithContext(ctx); err != nil {
			return
		}
		defer lock.Unlock()
		p.run(ctx)
	})
	return nil
}

func (p *Feature) run(ctx context.Context) {
	for ctx.Err() == nil {
		if !p.getConfiguration().Enabled {
			if _, ok := worker.Wait(ctx, p.wake, 10*time.Second); !ok {
				return
			}
			continue
		}
		if err := p.listen(ctx); err != nil && ctx.Err() == nil {
			p.reportError("Notifications event connection failed", "error", err)
		}
		if _, ok := worker.Wait(ctx, p.wake, 10*time.Second); !ok {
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
	index, appErr := p.api.KVGet(indexKey)
	if appErr != nil {
		return appErr
	}
	var initializing atomic.Bool
	initializing.Store(index == nil)
	var initialRoles map[string]bool
	if initializing.Load() {
		var err error
		initialRoles, err = p.initialRoles()
		if err != nil {
			return fmt.Errorf("load initial notification-free roles: %w", err)
		}
	}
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
	ws, err := model.NewWebSocketClient(endpoint, session.Token)
	if err != nil {
		return fmt.Errorf("connect notification bot WebSocket: %w", err)
	}
	ws.Listen()
	readerErrors := make(chan error, 1)
	authenticated := make(chan struct{}, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for {
			select {
			case response, ok := <-ws.ResponseChannel:
				if !ok {
					readerErrors <- errors.New("notification-free WebSocket closed")
					return
				}
				if response.Status != model.StatusOk {
					readerErrors <- errors.New("notification-free WebSocket authentication failed")
					return
				}
				select {
				case authenticated <- struct{}{}:
				default:
				}
			case event, ok := <-ws.EventChannel:
				if !ok {
					readerErrors <- errors.New("notification-free WebSocket closed")
					return
				}
				switch event.EventType() {
				case model.WebsocketEventUserAdded, model.WebsocketEventUserRemoved, model.WebsocketEventChannelMemberUpdated:
					if p.getConfiguration().Enabled {
						if err := p.recordEvent(event, initializing.Load()); err != nil {
							readerErrors <- err
							return
						}
					}
					p.signal()
				}
			}
		}
	}()
	defer func() {
		ws.Close()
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
		return errors.New("notification-free WebSocket authentication timed out")
	case <-authenticated:
	}
	p.runPass(&initializing, initialRoles)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-renew.C:
			return nil
		case <-ticker.C:
		case <-p.wake:
		case err := <-readerErrors:
			return err
		}
		if !p.getConfiguration().Enabled {
			return nil
		}
		p.runPass(&initializing, initialRoles)
	}
}

func (p *Feature) runPass(initializing *atomic.Bool, initialRoles map[string]bool) {
	if !initializing.Load() {
		if err := p.processEvents(); err != nil {
			p.reportError("Could not process notification-free events", "error", err)
			return
		}
	}
	if err := p.reconcileWithInitialRoles(initialRoles); err != nil {
		p.reportError("Could not reconcile notification-free channels", "error", err)
		return
	}

	initializing.Store(false)
	if err := p.processEvents(); err != nil {
		p.reportError("Could not process notification-free events", "error", err)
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
