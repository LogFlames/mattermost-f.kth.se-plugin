package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

type digestAdminTestAPI struct {
	*digestTestAPI
	admin bool
}

func (a *digestAdminTestAPI) HasPermissionTo(string, *model.Permission) bool { return a.admin }
func (a *digestAdminTestAPI) LogError(string, ...any)                        {}
func (a *digestAdminTestAPI) GetConfig() *model.Config {
	siteURL := "https://chat.example"
	return &model.Config{ServiceSettings: model.ServiceSettings{SiteURL: &siteURL}}
}
func (a *digestAdminTestAPI) KVSetWithExpiry(key string, data []byte, _ int64) *model.AppError {
	a.kv[key] = data
	return nil
}
func (a *digestAdminTestAPI) KVSetWithOptions(key string, data []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
	if !bytes.Equal(a.kv[key], options.OldValue) {
		return false, nil
	}
	a.kv[key] = data
	return true, nil
}

type digestAdminTestLock struct{}

func (digestAdminTestLock) LockWithContext(context.Context) error { return nil }
func (digestAdminTestLock) Unlock()                               {}

func TestAdminTestDigestPreviewAndPublish(t *testing.T) {
	p, base, state := testDigestPlugin(t)
	api := &digestAdminTestAPI{digestTestAPI: base, admin: true}
	p.API = api
	source := api.posts[state.Pending.References[0].ID]
	source.CreateAt = time.Now().Add(-time.Hour).UnixMilli()
	tooOld := &model.Post{Id: model.NewId(), ChannelId: "source", CreateAt: time.Now().Add(-7*24*time.Hour - 10*time.Second).UnixMilli(), Message: "old post"}
	api.posts[tooOld.Id] = tooOld
	inside := &model.Post{Id: model.NewId(), ChannelId: "source", CreateAt: time.Now().Add(-3 * 24 * time.Hour).UnixMilli(), Message: "recent post"}
	api.posts[inside.Id] = inside
	irrelevant := &model.Post{Id: model.NewId(), ChannelId: "source", CreateAt: time.Now().Add(-time.Hour).UnixMilli(), Message: "small group announcement"}
	api.posts[irrelevant.Id] = irrelevant
	api.kv["digest_state_daily"] = []byte(`{"slot":123,"through":456}`)
	api.kv["digest_state_weekly"] = []byte(`{"slot":789}`)
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	http.DefaultTransport = digestRoundTripper(func(request *http.Request) (*http.Response, error) {
		var payload struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		_, input, ok := strings.Cut(payload.Messages[1].Content, "\n")
		var batch struct {
			Candidates []digestPromptCandidate `json:"candidates"`
		}
		if !ok || json.Unmarshal([]byte(input), &batch) != nil || len(batch.Candidates) != 3 {
			t.Fatal("test digest did not select the weekly window")
		}
		ids := make(map[string]string)
		for _, candidate := range batch.Candidates {
			if len(candidate.Messages) != 1 {
				t.Fatal("expected one message per candidate")
			}
			ids[candidate.Messages[0].Text] = candidate.ID
		}
		if ids[source.Message] == "" || ids[inside.Message] == "" || ids[irrelevant.Message] == "" || ids[tooOld.Message] != "" {
			t.Fatal("test digest did not select the weekly window")
		}
		content := fmt.Sprintf(`{"items":[{"id":%q,"verdict":"current","category":"misc","rank":1,"en":{"title":"Title","text":"Summary"}},{"id":%q,"verdict":"outdated"},{"id":%q,"verdict":"irrelevant"}]}`, ids[source.Message], ids[inside.Message], ids[irrelevant.Message])
		response, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(response))}, nil
	})
	call := func(user, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/admin/"+path, strings.NewReader(body))
		request.Header.Set("Mattermost-User-Id", user)
		response := httptest.NewRecorder()
		p.ServeHTTP(nil, response, request)
		return response
	}
	makePreview := func() string {
		t.Helper()
		response := call("admin", "digest-preview", `{"cadence":"weekly","language":"en"}`)
		if response.Code != http.StatusOK {
			t.Fatalf("preview failed: %d %s", response.Code, response.Body)
		}
		var result struct {
			ID        string   `json:"id"`
			ChannelID string   `json:"channel_id"`
			Parts     []string `json:"parts"`
			Excluded  []struct {
				ID       string `json:"id"`
				Verdict  string `json:"verdict"`
				Messages []struct {
					Text string `json:"text"`
				} `json:"messages"`
			} `json:"excluded"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.ChannelID != "weekly-en" ||
			len(result.Parts) != 1 || !strings.Contains(result.Parts[0], "Summary") || !strings.Contains(result.Parts[0], "TEST DIGEST") ||
			len(result.Excluded) != 2 {
			t.Fatalf("unexpected preview: %+v, %v", result, err)
		}
		excluded := make(map[string]struct {
			verdict string
			text    string
		}, len(result.Excluded))
		for _, candidate := range result.Excluded {
			if len(candidate.Messages) != 1 {
				t.Fatalf("unexpected excluded candidate: %+v", candidate)
			}
			excluded[candidate.ID] = struct {
				verdict string
				text    string
			}{candidate.Verdict, candidate.Messages[0].Text}
		}
		if excluded["post:"+inside.Id].verdict != "outdated" || excluded["post:"+inside.Id].text != inside.Message ||
			excluded["post:"+irrelevant.Id].verdict != "irrelevant" || excluded["post:"+irrelevant.Id].text != irrelevant.Message {
			t.Fatalf("missing Mistral exclusions in preview: %+v", excluded)
		}
		return result.ID
	}
	id := makePreview()
	if api.creates != 0 {
		t.Fatal("preview published a post")
	}
	body := `{"preview_id":"` + id + `"}`
	if response := call("other-admin", "digest-publish", body); response.Code != http.StatusConflict {
		t.Fatalf("another admin used the preview: %d", response.Code)
	}
	response := call("admin", "digest-publish", body)
	if response.Code != http.StatusOK || api.creates != 1 || api.created[0].Id != "" || api.created[0].ChannelId != "weekly-en" || api.created[0].UserId != "en-bot" {
		t.Fatalf("unexpected publish: %d %s %+v", response.Code, response.Body, api.created)
	}
	if response = call("admin", "digest-publish", body); response.Code != http.StatusConflict || api.creates != 1 {
		t.Fatal("preview was published more than once")
	}
	if string(api.kv["digest_state_daily"]) != `{"slot":123,"through":456}` || string(api.kv["digest_state_weekly"]) != `{"slot":789}` {
		t.Fatal("test digest changed scheduled state")
	}
	id = makePreview()
	source.UpdateAt++
	response = call("admin", "digest-publish", `{"preview_id":"`+id+`"}`)
	if response.Code != http.StatusConflict || api.creates != 1 {
		t.Fatal("changed source should prevent publication")
	}
	api.admin = false
	if response = call("admin", "digest-preview", `{"cadence":"daily","language":"sv"}`); response.Code != http.StatusForbidden {
		t.Fatal("non-admin was allowed to generate a digest")
	}
}

func TestAdminCanPreviewAndPublishEmptyDigest(t *testing.T) {
	p, base, _ := testDigestPlugin(t)
	p.config.WeeklySendEmpty = true
	api := &digestAdminTestAPI{digestTestAPI: base, admin: true}
	p.API = api
	call := func(path, body string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/admin/"+path, strings.NewReader(body))
		request.Header.Set("Mattermost-User-Id", "admin")
		response := httptest.NewRecorder()
		p.ServeHTTP(nil, response, request)
		return response
	}
	response := call("digest-preview", `{"cadence":"weekly","language":"sv"}`)
	var preview struct {
		ID    string   `json:"id"`
		Parts []string `json:"parts"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &preview); err != nil || response.Code != http.StatusOK ||
		len(preview.Parts) != 1 || !strings.Contains(preview.Parts[0], "TESTUTSKICK") ||
		!strings.Contains(preview.Parts[0], "Veckobladet") || !strings.Contains(preview.Parts[0], "inga inlägg") {
		t.Fatalf("unexpected empty preview: %d %s, %v", response.Code, response.Body, err)
	}
	response = call("digest-publish", `{"preview_id":"`+preview.ID+`"}`)
	if response.Code != http.StatusOK || api.creates != 1 || api.created[0].Message != preview.Parts[0] || api.created[0].ChannelId != "weekly-sv" {
		t.Fatalf("unexpected empty preview publication: %d %s", response.Code, response.Body)
	}
}

func TestAdminCanClearCoverageWithoutClearingPendingWork(t *testing.T) {
	p, base, _ := testDigestPlugin(t)
	api := &digestAdminTestAPI{digestTestAPI: base, admin: true}
	p.API = api
	p.digestLock = digestAdminTestLock{}
	for _, cadence := range []string{"daily", "weekly"} {
		if err := p.writeState(cadence, digestState{Slot: time.Now().UnixMilli(), Through: time.Now().UnixMilli(), GenerationSlot: 1}); err != nil {
			t.Fatal(err)
		}
	}
	call := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/admin/digest-clear-state", strings.NewReader(body))
		request.Header.Set("Mattermost-User-Id", "admin")
		response := httptest.NewRecorder()
		p.ServeHTTP(nil, response, request)
		return response
	}
	capabilitiesRequest := httptest.NewRequest(http.MethodGet, "/admin/capabilities", nil)
	capabilitiesRequest.Header.Set("Mattermost-User-Id", "admin")
	capabilitiesResponse := httptest.NewRecorder()
	p.ServeHTTP(nil, capabilitiesResponse, capabilitiesRequest)
	var capabilities struct {
		Actions []string `json:"actions"`
	}
	if err := json.Unmarshal(capabilitiesResponse.Body.Bytes(), &capabilities); err != nil ||
		!slices.Contains(capabilities.Actions, "digest_clear_coverage") {
		t.Fatalf("coverage reset is missing from admin capabilities: %s (%v)", capabilitiesResponse.Body, err)
	}
	if response := call(`{"confirm":false}`); response.Code != http.StatusBadRequest {
		t.Fatalf("unconfirmed reset was accepted: %d %s", response.Code, response.Body)
	}
	response := call(`{"confirm":true}`)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "reconsider posts") {
		t.Fatalf("coverage reset failed: %d %s", response.Code, response.Body)
	}
	for _, test := range []struct {
		cadence string
		window  time.Duration
	}{
		{"daily", 24 * time.Hour},
		{"weekly", 7 * 24 * time.Hour},
	} {
		state, err := p.readState(test.cadence)
		age := time.Since(time.UnixMilli(state.Through))
		if err != nil || state.Slot != 0 || state.GenerationSlot != 0 || state.Pending != nil ||
			age < test.window || age > test.window+time.Second {
			t.Fatalf("unexpected %s state after reset: %+v, age=%s, err=%v", test.cadence, state, age, err)
		}
	}

	dailyBefore := string(api.kv["digest_state_daily"])
	weeklyBefore, err := json.Marshal(digestState{Pending: &digestRun{Parts: []digestPart{{PostID: model.NewId()}}}})
	if err != nil {
		t.Fatal(err)
	}
	api.kv["digest_state_weekly"] = weeklyBefore
	response = call(`{"confirm":true}`)
	if response.Code != http.StatusConflict || string(api.kv["digest_state_daily"]) != dailyBefore ||
		string(api.kv["digest_state_weekly"]) != string(weeklyBefore) {
		t.Fatalf("pending work was cleared or reset partially: %d %s", response.Code, response.Body)
	}
}

func TestAdminTestDigestUnknownPublicationDoesNotRetry(t *testing.T) {
	p, base, _ := testDigestPlugin(t)
	api := &digestAdminTestAPI{digestTestAPI: base, admin: true}
	p.API = api
	hash, err := digestContentConfigHash(p.config)
	if err != nil {
		t.Fatal(err)
	}

	id := model.NewId()
	preview := adminDigestPreview{
		UserID: "admin", Cadence: "daily", SiteURL: "https://chat.example", ExpiresAt: time.Now().Add(time.Minute).UnixMilli(),
		Run: digestRun{ConfigHash: hash, Destinations: []digestDestination{{Language: "en", ChannelID: "daily-en"}},
			Parts: []digestPart{{ID: model.NewId(), UserID: "en-bot", ChannelID: "daily-en", Message: "test"}}},
	}
	data, err := json.Marshal(preview)
	if err != nil {
		t.Fatal(err)
	}
	api.kv[digestPreviewPrefix+id] = data
	api.failAfter = true
	call := func() *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/admin/digest-publish", strings.NewReader(`{"preview_id":"`+id+`"}`))
		request.Header.Set("Mattermost-User-Id", "admin")
		response := httptest.NewRecorder()
		p.ServeHTTP(nil, response, request)
		return response
	}
	if response := call(); response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "may have") {
		t.Fatalf("unknown result not reported: %d %s", response.Code, response.Body)
	}
	if response := call(); response.Code != http.StatusConflict || api.creates != 1 {
		t.Fatal("unknown publication was retried")
	}
}

func TestAdminTestDigestRejectsExpiredOrDisabledPreview(t *testing.T) {
	for _, change := range []string{"expired", "disabled", "destination", "permission"} {
		t.Run(change, func(t *testing.T) {
			p, base, _ := testDigestPlugin(t)
			api := &digestAdminTestAPI{digestTestAPI: base, admin: true}
			p.API = api
			hash, err := digestContentConfigHash(p.config)
			if err != nil {
				t.Fatal(err)
			}
			preview := adminDigestPreview{
				UserID: "admin", Cadence: "daily", SiteURL: "https://chat.example", ExpiresAt: time.Now().Add(time.Minute).UnixMilli(),
				Run: digestRun{ConfigHash: hash, Destinations: []digestDestination{{Language: "en", ChannelID: "daily-en"}},
					Parts: []digestPart{{ID: model.NewId(), UserID: "en-bot", ChannelID: "daily-en", Message: "test"}}},
			}
			switch change {
			case "expired":
				preview.ExpiresAt = time.Now().Add(-time.Second).UnixMilli()
			case "disabled":
				p.config.Enabled = false
			case "destination":
				p.config.DailyEN = ""
			case "permission":
				api.admin = false
			}
			id := model.NewId()
			data, err := json.Marshal(preview)
			if err != nil {
				t.Fatal(err)
			}
			api.kv[digestPreviewPrefix+id] = data
			request := httptest.NewRequest(http.MethodPost, "/admin/digest-publish", strings.NewReader(`{"preview_id":"`+id+`"}`))
			request.Header.Set("Mattermost-User-Id", "admin")
			response := httptest.NewRecorder()
			p.ServeHTTP(nil, response, request)
			if response.Code < 400 || api.creates != 0 {
				t.Fatalf("unsafe publication: status=%d posts=%d", response.Code, api.creates)
			}
		})
	}
}

func TestDashboardStatusIsAdminOnlyAndReportsBlockedRun(t *testing.T) {
	p, base, state := testDigestPlugin(t)
	api := &digestAdminTestAPI{digestTestAPI: base}
	p.API = api
	state.Pending.Slot = time.Now().Add(-2 * time.Hour).UnixMilli()
	data, _ := json.Marshal(state)
	api.kv["digest_state_daily"] = data
	p.configState.Record(fmt.Errorf("invalid weekly digest day"))
	request := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/status", nil)
		req.Header.Set("Mattermost-User-Id", "user")
		p.ServeHTTP(nil, recorder, req)
		return recorder
	}
	if code := request().Code; code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d", code)
	}
	api.admin = true
	var body struct {
		Items []struct{ Label, Value, Level string } `json:"items"`
	}
	if err := json.NewDecoder(request().Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	levels := map[string]string{}
	for _, item := range body.Items {
		levels[item.Label] = item.Level
	}
	if levels["Pending daily run"] != "warning" || levels["Pending weekly run"] != "ok" || levels["Configuration"] != "error" {
		t.Fatalf("status = %+v", body.Items)
	}
}
