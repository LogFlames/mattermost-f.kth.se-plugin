package channelselector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type notificationFreeSocketAPI struct {
	plugin.API
	mu       sync.Mutex
	values   map[string][]byte
	siteURL  string
	received chan string
	revoked  chan string
}

func (a *notificationFreeSocketAPI) GetConfig() *model.Config {
	config := &model.Config{}
	config.ServiceSettings.SiteURL = &a.siteURL
	return config
}
func (a *notificationFreeSocketAPI) GetUser(id string) (*model.User, *model.AppError) {
	return &model.User{Id: id, IsBot: true}, nil
}
func (a *notificationFreeSocketAPI) CreateSession(session *model.Session) (*model.Session, *model.AppError) {
	session.Id = "session"
	session.Token = "test-token"
	return session, nil
}
func (a *notificationFreeSocketAPI) RevokeSession(id string) *model.AppError {
	a.revoked <- id
	return nil
}
func (a *notificationFreeSocketAPI) KVGet(key string) ([]byte, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]byte(nil), a.values[key]...), nil
}
func (a *notificationFreeSocketAPI) KVSet(key string, value []byte) *model.AppError {
	a.mu.Lock()
	a.values[key] = append([]byte(nil), value...)
	a.mu.Unlock()
	if strings.HasPrefix(key, eventPrefix) {
		a.received <- string(value)
	}
	return nil
}
func (a *notificationFreeSocketAPI) KVDelete(key string) *model.AppError {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.values, key)
	return nil
}
func (a *notificationFreeSocketAPI) KVList(page, perPage int) ([]string, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var keys []string
	for key := range a.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	start := page * perPage
	if start >= len(keys) {
		return nil, nil
	}
	end := start + perPage
	if end > len(keys) {
		end = len(keys)
	}
	return keys[start:end], nil
}
func (a *notificationFreeSocketAPI) LogError(string, ...any) {}

func TestNotificationFreeWebSocketRoleEvent(t *testing.T) {
	ready := make(chan struct{})
	send := make(chan struct{})
	stop := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/websocket" {
			http.NotFound(w, r)
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()
		var request model.WebSocketRequest
		if err := conn.ReadJSON(&request); err != nil {
			t.Errorf("read authentication: %v", err)
			return
		}
		if request.Action != string(model.WebsocketAuthenticationChallenge) || request.Data["token"] != "test-token" {
			t.Errorf("invalid authentication request")
			return
		}
		if err := conn.WriteJSON(model.NewWebSocketResponse(model.StatusOk, request.Seq, nil)); err != nil {
			t.Errorf("write authentication response: %v", err)
			return
		}
		close(ready)
		select {
		case <-send:
		case <-stop:
			return
		}
		member, err := json.Marshal(model.ChannelMember{UserId: "selector", ChannelId: "channel", SchemeAdmin: true})
		if err != nil {
			t.Errorf("encode member: %v", err)
			return
		}
		event := model.NewWebSocketEvent(model.WebsocketEventChannelMemberUpdated, "", "channel", "", nil, "")
		event.Add("channelMember", string(member))
		joined := model.NewWebSocketEvent(model.WebsocketEventUserAdded, "", "channel", "", nil, "")
		joined.Add("user_id", "bob")
		for _, e := range []*model.WebSocketEvent{joined, event} {
			payload, err := e.ToJSON()
			if err != nil {
				t.Errorf("encode event: %v", err)
				return
			}
			if err := conn.WriteMessage(websocket.TextMessage, payload); err != nil {
				t.Errorf("write event: %v", err)
				return
			}
		}
		_, _, _ = conn.ReadMessage()
	}))
	defer server.Close()
	defer close(stop)
	api := &notificationFreeSocketAPI{
		siteURL: server.URL, values: map[string][]byte{},
		received: make(chan string, 4), revoked: make(chan string, 1),
	}
	p := &Feature{
		botID: "selector", wake: make(chan struct{}, 1),
		config: Config{Enabled: true, IncludeTownSquare: true}, definition: testDefinition(),
	}
	p.api = api
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.listen(ctx) }()
	defer cancel()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("WebSocket did not authenticate")
	}
	close(send)
	select {
	case raw := <-api.received:
		var queued queuedEvent
		if err := json.Unmarshal([]byte(raw), &queued); err != nil {
			t.Fatal(err)
		}
		if queued.Kind != "role" || queued.ChannelID != "channel" || !queued.Admin {
			t.Fatalf("unexpected queued event %#v", queued)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("role event was not queued")
	}
	select {
	case raw := <-api.received:
		t.Fatalf("membership WebSocket event was queued: %s", raw)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("WebSocket worker did not stop")
	}
	select {
	case id := <-api.revoked:
		if id != "session" {
			t.Fatalf("unexpected revoked session %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("bot session was not revoked")
	}
}
