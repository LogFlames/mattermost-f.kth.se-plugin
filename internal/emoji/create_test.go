package emoji

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type createTestAPI struct {
	plugin.API
	mu        sync.Mutex
	config    *model.Config
	emojis    map[string]*model.Emoji
	lookupErr *model.AppError
	sessions  int
	revoked   []string
	revokeErr *model.AppError
}

func (a *createTestAPI) GetEmojiByName(name string) (*model.Emoji, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lookupErr != nil {
		return nil, a.lookupErr
	}
	if emoji := a.emojis[name]; emoji != nil {
		return emoji, nil
	}
	return nil, model.NewAppError("GetEmojiByName", "missing", nil, "", http.StatusNotFound)
}
func (a *createTestAPI) GetConfig() *model.Config { return a.config }
func (a *createTestAPI) GetUser(id string) (*model.User, *model.AppError) {
	return &model.User{Id: id, IsBot: true, Roles: "system_user"}, nil
}
func (a *createTestAPI) CreateSession(session *model.Session) (*model.Session, *model.AppError) {
	a.sessions++
	session.Id = "session"
	session.Token = "test-token"
	return session, nil
}
func (a *createTestAPI) RevokeSession(id string) *model.AppError {
	a.revoked = append(a.revoked, id)
	return a.revokeErr
}

func TestEnsureCreatesMissingEmojiAndReusesExisting(t *testing.T) {
	api := &createTestAPI{emojis: map[string]*model.Emoji{"existing": {Name: "existing"}}}
	images := map[string][]byte{"first": []byte("first image"), "second": []byte("second image")}
	var created []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v4/emoji" || r.Header.Get("Authorization") != model.HeaderBearer+" test-token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		var emoji model.Emoji
		if err := json.Unmarshal([]byte(r.FormValue("emoji")), &emoji); err != nil {
			t.Error(err)
		}
		image, header, err := r.FormFile("image")
		if err != nil {
			t.Error(err)
			http.Error(w, "missing image", http.StatusBadRequest)
			return
		}
		data, err := io.ReadAll(image)
		image.Close()
		if err != nil || !bytes.Equal(data, images[emoji.Name]) || header.Filename != emoji.Name+".png" || emoji.CreatorId != "bot" {
			t.Errorf("incorrect image, filename or creator for %s", emoji.Name)
		}
		api.mu.Lock()
		created = append(created, emoji.Name)
		api.emojis[emoji.Name] = &emoji
		api.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(emoji)
	}))
	defer server.Close()
	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	siteURL := "https://example.invalid"
	listenAddress := serverURL.Host
	api.config = &model.Config{}
	api.config.ServiceSettings.SiteURL = &siteURL
	api.config.ServiceSettings.ListenAddress = &listenAddress
	definitions := []Definition{
		{Name: "existing", Image: []byte("unchanged"), Filename: "existing.png"},
		{Name: "first", Image: images["first"], Filename: "first.png"},
		{Name: "second", Image: images["second"], Filename: "second.png"},
	}
	if err := Ensure(context.Background(), api, "bot", definitions); err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	if len(created) != 2 || created[0] != "first" || created[1] != "second" {
		t.Errorf("unexpected creation: %v", created)
	}
	api.mu.Unlock()
	if api.sessions != 1 || len(api.revoked) != 1 || api.revoked[0] != "session" {
		t.Fatalf("unexpected session cleanup: sessions=%d revoked=%v", api.sessions, api.revoked)
	}
	if err := Ensure(context.Background(), api, "bot", definitions); err != nil || api.sessions != 1 {
		t.Fatalf("existing emoji should be reused: %v", err)
	}
}

func TestEnsureReportsFailuresAndRevokesSession(t *testing.T) {
	api := &createTestAPI{emojis: map[string]*model.Emoji{}, lookupErr: model.NewAppError("lookup", "failed", nil, "", http.StatusInternalServerError)}
	definitions := []Definition{{Name: "first", Image: []byte("image"), Filename: "first.png"}}
	if err := Ensure(context.Background(), api, "bot", definitions); err == nil || api.sessions != 0 {
		t.Fatalf("lookup failure did not stop creation: %v", err)
	}
	api.lookupErr = nil
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "permission denied", http.StatusForbidden)
	}))
	defer server.Close()
	api.config = &model.Config{}
	api.config.ServiceSettings.SiteURL = &server.URL
	api.revokeErr = model.NewAppError("revoke", "failed", nil, "", http.StatusInternalServerError)
	err := Ensure(context.Background(), api, "bot", definitions)
	var creationErr *CreationError
	if !errors.As(err, &creationErr) || creationErr.Name != "first" || creationErr.StatusCode != http.StatusForbidden ||
		!errors.Is(err, api.revokeErr) || len(api.revoked) != 1 {
		t.Fatalf("creation or cleanup failure not reported: err=%v revoked=%v", err, api.revoked)
	}
}

func TestAPIURLRejectsUnsafeEndpoints(t *testing.T) {
	config := &model.Config{}
	siteURL := "http://example.com"
	config.ServiceSettings.SiteURL = &siteURL
	if _, err := apiURL(config); err == nil {
		t.Fatal("accepted remote plaintext URL")
	}
	siteURL = "https://user:password@example.com"
	if _, err := apiURL(config); err == nil {
		t.Fatal("accepted URL containing credentials")
	}
}
