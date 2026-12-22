package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mistral"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type digestTestAPI struct {
	plugin.API
	channels      map[string]*model.Channel
	posts         map[string]*model.Post
	postErrors    map[string]*model.AppError
	kv            map[string][]byte
	creates       int
	created       []*model.Post
	kvGets        int
	postPageReads int
	postPageErrs  map[string]*model.AppError
	postsHook     func()
	failBefore    bool
	failAfter     bool
}

func (a *digestTestAPI) GetChannel(id string) (*model.Channel, *model.AppError) {
	return a.channels[id], nil
}

func (a *digestTestAPI) HasPermissionToChannel(string, string, *model.Permission) bool {
	return false
}

func (a *digestTestAPI) GetPost(id string) (*model.Post, *model.AppError) {
	if err := a.postErrors[id]; err != nil {
		return nil, err
	}
	if post := a.posts[id]; post != nil {
		return post, nil
	}
	return nil, model.NewAppError("GetPost", "not_found", nil, "", http.StatusNotFound)
}

func (a *digestTestAPI) GetPostsForChannel(channelID string, _, _ int) (*model.PostList, *model.AppError) {
	a.postPageReads++
	if a.postsHook != nil {
		a.postsHook()
	}
	if err := a.postPageErrs[channelID]; err != nil {
		return nil, err
	}
	list := &model.PostList{Posts: make(map[string]*model.Post)}
	for id, post := range a.posts {
		if post.ChannelId == channelID {
			list.Order = append(list.Order, id)
			list.Posts[id] = post
		}
	}
	return list, nil
}

func (a *digestTestAPI) GetPostThread(string) (*model.PostList, *model.AppError) {
	return &model.PostList{Posts: map[string]*model.Post{}}, nil
}

func (a *digestTestAPI) GetTeam(id string) (*model.Team, *model.AppError) {
	return &model.Team{Id: id, Name: "team"}, nil
}

func (a *digestTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.creates++
	a.created = append(a.created, post)
	if post.Id != "" {
		return nil, model.NewAppError("CreatePost", "invalid_id", nil, "You cannot update an existing Post.", http.StatusBadRequest)
	}
	if a.failBefore {
		a.failBefore = false
		return nil, model.NewAppError("CreatePost", "unknown", nil, "", http.StatusInternalServerError)
	}
	created := post.Clone()
	created.Id = model.NewId()
	created.CreateAt = time.Now().UnixMilli()
	a.posts[created.Id] = created
	if a.failAfter {
		a.failAfter = false
		return nil, model.NewAppError("CreatePost", "unknown", nil, "", http.StatusInternalServerError)
	}
	return created, nil
}

func (a *digestTestAPI) LogError(string, ...any) {}

func (a *digestTestAPI) KVSet(key string, value []byte) *model.AppError {
	a.kv[key] = value
	return nil
}

func (a *digestTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	a.kvGets++
	return a.kv[key], nil
}

type digestRoundTripper func(*http.Request) (*http.Response, error)

func (f digestRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func testDigestPlugin(t *testing.T) (*Plugin, *digestTestAPI, digestState) {
	t.Helper()
	api := &digestTestAPI{channels: map[string]*model.Channel{}, posts: map[string]*model.Post{}, kv: map[string][]byte{}}
	for _, id := range []string{"source", "daily-sv", "daily-en", "weekly-sv", "weekly-en"} {
		api.channels[id] = &model.Channel{Id: id, TeamId: "team", Type: model.ChannelTypeOpen}
	}
	api.channels["current"] = &model.Channel{Id: "current", TeamId: "team", Type: model.ChannelTypePrivate}
	config := configuration{
		Enabled: true, SourceChannelsSV: []string{"source"}, SourceChannelsEN: []string{"source"}, CurrentChannel: "current",
		DailySV: "daily-sv", DailyEN: "daily-en", WeeklySV: "weekly-sv", WeeklyEN: "weekly-en",
		APIKey: "key", Model: mistral.ModelSettings{ID: "model"}, SystemPrompt: "system", UserPrompt: "user",
	}
	hash, err := digestContentConfigHash(config)
	if err != nil {
		t.Fatal(err)
	}
	source := &model.Post{Id: model.NewId(), ChannelId: "source", Message: "original", UpdateAt: 12}
	api.posts[source.Id] = source
	state := digestState{Pending: &digestRun{
		Through: time.Now().UnixMilli(), ConfigHash: hash,
		Destinations: []digestDestination{{Language: "sv", ChannelID: "daily-sv"}, {Language: "en", ChannelID: "daily-en"}},
		References:   []digestPostRef{{ID: source.Id, ChannelID: "source", UpdateAt: source.UpdateAt}},
		Parts:        []digestPart{{ID: model.NewId(), UserID: "sv-bot", ChannelID: "daily-sv", Message: "digest"}},
	}}
	return &Plugin{MattermostPlugin: plugin.MattermostPlugin{API: api}, config: config, botID: "bot", swedishBotID: "sv-bot", englishBotID: "en-bot"}, api, state
}

func TestReadStateRejectsJSONNull(t *testing.T) {
	p, api, _ := testDigestPlugin(t)
	api.kv["digest_state_daily"] = []byte("null")
	if _, err := p.readState("daily"); err == nil {
		t.Fatal("JSON null should not be treated as an uninitialized digest state")
	}
}

func setDigestScheduleBefore(p *Plugin, cadence string, now time.Time) {
	scheduled := now.Add(-10 * time.Minute)
	switch cadence {
	case "daily":
		p.config.DailyTime = scheduled.Format("15:04")
	case "weekly":
		p.config.WeeklyDay = strings.ToLower(scheduled.Weekday().String())
		p.config.WeeklyTime = scheduled.Format("15:04")
	}
}

func TestPublishRunRecoversUnknownOutcomeWithoutDuplicate(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	state.Pending.Parts = append(state.Pending.Parts, digestPart{
		ID: model.NewId(), UserID: "en-bot", ChannelID: "daily-en", Message: "english digest",
	})
	if err := p.writeState("daily", state); err != nil {
		t.Fatal(err)
	}
	api.failAfter = true
	if err := p.publishRun("daily", &state); err == nil {
		t.Fatal("unknown publication outcome should be reported")
	}
	var err error
	state, err = p.readState("daily")
	if err != nil || state.Pending == nil || state.Pending.Parts[0].PostID != "" {
		t.Fatalf("unknown outcome should remain searchable by post property: %+v, %v", state, err)
	}
	if err := p.publishRun("daily", &state); err != nil {
		t.Fatal(err)
	}
	if api.creates != 2 || state.Pending.Parts[0].PostID == "" || state.Pending.Parts[1].PostID == "" {
		t.Fatalf("creates=%d state=%+v", api.creates, state)
	}
	if api.posts[state.Pending.Parts[0].PostID].UserId != "sv-bot" {
		t.Fatal("Swedish digest was posted with the wrong identity")
	}
	if api.posts[state.Pending.Parts[1].PostID].UserId != "en-bot" {
		t.Fatal("English digest was posted with the wrong identity")
	}
}

func TestPublishRunChecksEachDestinationOnceBeforePosting(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	state.Pending.Parts = append(state.Pending.Parts, digestPart{
		ID: model.NewId(), UserID: "en-bot", ChannelID: "daily-en", Message: "english digest",
	})
	if err := p.publishRun("daily", &state); err != nil {
		t.Fatal(err)
	}
	if api.postPageReads != len(state.Pending.Parts) || api.creates != len(state.Pending.Parts) {
		t.Fatalf("duplicate lookups=%d posts=%d parts=%d", api.postPageReads, api.creates, len(state.Pending.Parts))
	}
}

func TestPublishRunRetriesOnlyAfterDuplicateLookup(t *testing.T) {
	for _, invalidated := range []bool{false, true} {
		t.Run(fmt.Sprintf("invalidated=%t", invalidated), func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			if err := p.writeState("daily", state); err != nil {
				t.Fatal(err)
			}
			api.failBefore = true
			if err := p.publishRun("daily", &state); err == nil {
				t.Fatal("failed publication should be reported")
			}
			state, err := p.readState("daily")
			if err != nil || state.Pending == nil || state.Pending.Parts[0].PostID != "" {
				t.Fatalf("failed post should remain pending without an attempt flag: %+v, %v", state, err)
			}
			if invalidated {
				api.posts[state.Pending.References[0].ID].UpdateAt++
			}
			err = p.publishRun("daily", &state)
			if invalidated {
				if err == nil || state.Pending != nil || api.creates != 1 {
					t.Fatalf("invalid unpublished work should be discarded: %v, %+v", err, state.Pending)
				}
				return
			}
			if err != nil || state.Pending == nil || state.Pending.Parts[0].PostID == "" || api.creates != 2 {
				t.Fatalf("post was not retried after duplicate lookup found nothing: %v, %+v", err, state.Pending)
			}
		})
	}
}

func TestPublishRunRechecksDisabledAfterSavingAttempt(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	api.postsHook = func() {
		p.config.Enabled = false
	}
	if err := p.publishRun("daily", &state); err == nil || api.creates != 0 {
		t.Fatal("disabled digest must stop after the duplicate lookup")
	}
	if state.Pending == nil {
		t.Fatal("unpublished digest should remain resumable")
	}
}

func TestOptionalDestinationsValidateIndependently(t *testing.T) {
	p, _, _ := testDigestPlugin(t)
	for _, test := range []struct {
		name   string
		change func(*configuration)
		valid  bool
	}{
		{"daily-sv-unset", func(c *configuration) { c.DailySV = "" }, true},
		{"daily-en-unset", func(c *configuration) { c.DailyEN = "" }, true},
		{"weekly-sv-unset", func(c *configuration) { c.WeeklySV = "" }, true},
		{"weekly-en-unset", func(c *configuration) { c.WeeklyEN = "" }, true},
		{"all-unset", func(c *configuration) { c.DailySV, c.DailyEN, c.WeeklySV, c.WeeklyEN = "", "", "", "" }, true},
		{"missing-swedish-sources", func(c *configuration) { c.SourceChannelsSV = nil }, false},
		{"missing-english-sources", func(c *configuration) { c.SourceChannelsEN = nil }, false},
		{"invalid-daily-time", func(c *configuration) { c.DailyTime = "25:00" }, false},
		{"invalid-weekly-time", func(c *configuration) { c.WeeklyTime = "9:30" }, false},
		{"invalid-weekly-day", func(c *configuration) { c.WeeklyDay = "funday" }, false},
		{"duplicate", func(c *configuration) { c.WeeklyEN = c.DailySV }, false},
		{"source-as-destination", func(c *configuration) { c.DailyEN = c.SourceChannelsSV[0] }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := p.config
			test.change(&config)
			if err := p.validateConfiguration(config); (err == nil) != test.valid {
				t.Fatalf("configuration error = %v, valid = %v", err, test.valid)
			}
		})
	}
}

func TestUnconfiguredCadenceDoesNotRunOrResume(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	p.config.DailySV, p.config.DailyEN = "", ""
	if err := p.writeState("daily", state); err != nil {
		t.Fatal(err)
	}
	before := string(api.kv["digest_state_daily"])
	if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", time.Now()); err != nil {
		t.Fatal(err)
	}
	if api.kvGets != 0 || api.creates != 0 || string(api.kv["digest_state_daily"]) != before {
		t.Fatal("disabled cadence must not read, publish or advance pending work")
	}
	p.config.WeeklySV, p.config.WeeklyEN = "", ""
	p.runDue(context.Background())
	if api.kvGets != 0 || api.creates != 0 {
		t.Fatal("fully disabled destinations must not run work")
	}
}

func TestPendingRunSkipsOnlyDisabledDestination(t *testing.T) {
	for _, test := range []struct {
		name        string
		disableSV   bool
		alreadySent bool
	}{
		{"swedish-disabled", true, false},
		{"english-disabled", false, false},
		{"disabled-after-unknown-outcome", true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			state.Pending.Parts = append(state.Pending.Parts, digestPart{
				ID: model.NewId(), UserID: "en-bot", ChannelID: "daily-en", Message: "english digest",
			})
			disabled := 1
			if test.disableSV {
				p.config.DailySV = ""
				disabled = 0
			} else {
				p.config.DailyEN = ""
			}
			if test.alreadySent {
				part := &state.Pending.Parts[disabled]
				post := &model.Post{Id: model.NewId(), UserId: part.UserID, ChannelId: part.ChannelID, Message: part.Message}
				post.AddProp(digestPartProperty, part.ID)
				api.posts[post.Id] = post
			}
			if err := p.publishRun("daily", &state); err != nil {
				t.Fatal(err)
			}
			wantParts := 1
			if test.alreadySent {
				// The committed post for the removed destination is recorded rather than discarded.
				wantParts = 2
			}
			if api.creates != 1 || len(state.Pending.Parts) != wantParts || slices.ContainsFunc(state.Pending.Parts, func(part digestPart) bool { return part.PostID == "" }) {
				t.Fatalf("enabled post was not published exactly once: %+v", state.Pending.Parts)
			}
		})
	}
}

func TestNewDestinationRegeneratesUnpublishedPendingRun(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	state.Pending.Destinations = state.Pending.Destinations[:1]
	if err := p.publishRun("daily", &state); err == nil || state.Pending != nil || api.creates != 0 {
		t.Fatalf("new destination should regenerate unpublished work: err=%v state=%+v", err, state.Pending)
	}
}

func TestRemovedDestinationKeepsUnknownOutcomePublication(t *testing.T) {
	for _, test := range []string{"published", "partial", "lookup-failure"} {
		t.Run(test, func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			now := time.Now()
			setDigestScheduleBefore(p, "daily", now)
			p.config.WeeklySV, p.config.WeeklyEN = "", ""
			previousThrough := now.Add(-24 * time.Hour).UnixMilli()
			state.Slot, state.Through = now.Add(-24*time.Hour).UnixMilli(), previousThrough
			state.Pending.Slot = now.Add(-time.Minute).UnixMilli()
			state.Pending.Parts = append(state.Pending.Parts, digestPart{
				ID: model.NewId(), UserID: "en-bot", ChannelID: "daily-en", Message: "english digest",
			})
			if err := p.writeState("daily", state); err != nil {
				t.Fatal(err)
			}
			api.failAfter = true
			if err := p.publishRun("daily", &state); err == nil {
				t.Fatal("unknown publication outcome should be reported")
			}
			var swedishPostID string
			for id, post := range api.posts {
				if post.ChannelId == "daily-sv" {
					swedishPostID = id
				}
			}
			p.config.DailySV = ""

			switch test {
			case "published":
				state, err := p.readState("daily")
				if err != nil {
					t.Fatal(err)
				}
				if err := p.publishRun("daily", &state); err != nil {
					t.Fatal(err)
				}
				if api.creates != 2 || len(state.Pending.Parts) != 2 || state.Pending.Parts[0].PostID != swedishPostID || state.Pending.Parts[1].PostID == "" {
					t.Fatalf("committed post for removed destination was discarded: creates=%d parts=%+v", api.creates, state.Pending.Parts)
				}
				return
			case "partial":
				api.posts[state.Pending.References[0].ID].UpdateAt++
			case "lookup-failure":
				api.postPageErrs = map[string]*model.AppError{"daily-sv": model.NewAppError("GetPostsForChannel", "unavailable", nil, "", http.StatusServiceUnavailable)}
			}
			if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", now); err == nil {
				t.Fatal("unresolved publication should not complete the run")
			}
			state, err := p.readState("daily")
			if err != nil || state.Pending == nil || len(state.Pending.Parts) != 2 || state.Through != previousThrough || api.creates != 1 {
				t.Fatalf("unresolved run was pruned or advanced coverage: state=%+v creates=%d err=%v", state, api.creates, err)
			}
			wantSwedishID := swedishPostID
			if test == "lookup-failure" {
				wantSwedishID = ""
			}
			if state.Pending.Parts[0].PostID != wantSwedishID || state.Pending.Parts[1].PostID != "" {
				t.Fatalf("publication records are wrong: %+v", state.Pending.Parts)
			}
		})
	}
}

func TestConfiguredDestinationRunsWithoutOtherLanguage(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	for _, test := range []struct {
		cadence, language, channel, bot string
	}{
		{"daily", "sv", "daily-sv", "sv-bot"},
		{"daily", "en", "daily-en", "en-bot"},
		{"weekly", "sv", "weekly-sv", "sv-bot"},
		{"weekly", "en", "weekly-en", "en-bot"},
	} {
		t.Run(test.cadence+"-"+test.language, func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			p.config.DailySV, p.config.DailyEN, p.config.WeeklySV, p.config.WeeklyEN = "", "", "", ""
			now := time.Now()
			setDigestScheduleBefore(p, test.cadence, now)
			switch test.channel {
			case "daily-sv":
				p.config.DailySV = test.channel
			case "daily-en":
				p.config.DailyEN = test.channel
			case "weekly-sv":
				p.config.WeeklySV = test.channel
			case "weekly-en":
				p.config.WeeklyEN = test.channel
			}
			if err := p.writeState(test.cadence, digestState{Slot: 1, Through: now.Add(-24 * time.Hour).UnixMilli()}); err != nil {
				t.Fatal(err)
			}
			source := api.posts[state.Pending.References[0].ID]
			source.CreateAt = now.Add(-time.Hour).UnixMilli()
			requests := 0
			http.DefaultTransport = digestRoundTripper(func(request *http.Request) (*http.Response, error) {
				requests++
				var payload struct {
					Messages []struct {
						Content string `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if len(payload.Messages) != 2 || !strings.Contains(payload.Messages[0].Content, `"`+test.language+`":{"title"`) {
					t.Fatalf("request missing selected language: %+v", payload.Messages)
				}
				other := "en"
				if test.language == "en" {
					other = "sv"
				}
				if strings.Contains(payload.Messages[0].Content, `"`+other+`":{"title"`) {
					t.Fatal("request included an unconfigured language")
				}
				content := fmt.Sprintf(`{"items":[{"id":"1","verdict":"current","category":"misc","rank":1,"%s":{"title":"Title","text":"Summary"}}]}`, test.language)
				response, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(response)))}, nil
			})
			if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", test.cadence, now); err != nil {
				t.Fatal(err)
			}
			if requests != 1 || api.creates != 1 {
				t.Fatalf("requests=%d posts=%d", requests, api.creates)
			}
			for _, post := range api.posts {
				if post.UserId == test.bot && post.ChannelId == test.channel && strings.Contains(post.Message, "Summary") {
					return
				}
			}
			t.Fatal("configured destination did not receive its digest")
		})
	}
}

func TestEmptyDigestPublication(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	for _, cadence := range []string{"daily", "weekly"} {
		for _, enabled := range []bool{false, true} {
			for _, excluded := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/enabled=%t/excluded=%t", cadence, enabled, excluded), func(t *testing.T) {
					p, api, state := testDigestPlugin(t)
					p.config.DailySendEmpty = cadence == "daily" && enabled || cadence == "weekly" && !enabled
					p.config.WeeklySendEmpty = cadence == "weekly" && enabled || cadence == "daily" && !enabled
					now := time.Now()
					setDigestScheduleBefore(p, cadence, now)
					source := api.posts[state.Pending.References[0].ID]
					if excluded {
						source.CreateAt = now.Add(-time.Hour).UnixMilli()
					}
					requests := 0
					http.DefaultTransport = digestRoundTripper(func(*http.Request) (*http.Response, error) {
						requests++
						content := `{"items":[{"id":"1","verdict":"irrelevant"}]}`
						response, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
						if err != nil {
							t.Fatal(err)
						}
						return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(response)))}, nil
					})
					if err := p.writeState(cadence, digestState{Slot: 1, Through: now.Add(-24 * time.Hour).UnixMilli()}); err != nil {
						t.Fatal(err)
					}
					if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", cadence, now); err != nil {
						t.Fatal(err)
					}
					wantRequests := 0
					if excluded {
						wantRequests = 2
					}
					wantPosts := 0
					if enabled {
						wantPosts = 2
					}
					if requests != wantRequests || api.creates != wantPosts {
						t.Fatalf("got %d requests and %d posts, want %d and %d", requests, api.creates, wantRequests, wantPosts)
					}
					slot, err := latestDigestSlot(cadence, p.config.DailyTime, p.config.WeeklyDay, p.config.WeeklyTime, now, now.Location())
					if err != nil {
						t.Fatal(err)
					}
					saved, err := p.readState(cadence)
					if err != nil || saved.Pending != nil || saved.Slot != slot.UnixMilli() || saved.Through != now.UnixMilli() {
						t.Fatalf("coverage not advanced: %+v, %v", saved, err)
					}
					for _, post := range api.created {
						title, notice := "Daily brief", "There are no items to report in today's daily brief."
						if cadence == "weekly" {
							title, notice = "Weekly brief", "There are no items to report in this week's weekly brief."
						}
						if post.UserId == "sv-bot" {
							title, notice = "Dagbladet", "Det finns inga inlägg att rapportera i dagens dagblad."
							if cadence == "weekly" {
								title, notice = "Veckobladet", "Det finns inga inlägg att rapportera i veckans veckoblad."
							}
						} else if post.UserId != "en-bot" {
							t.Fatalf("unexpected publisher %s", post.UserId)
						}
						want := "### **" + title + " · " + slot.Format("2006-01-02") + "**\n\n*" + notice + "*"
						if post.Message != want || post.ChannelId != cadence+"-"+map[string]string{"sv-bot": "sv", "en-bot": "en"}[post.UserId] {
							t.Errorf("unexpected empty digest in %s: %q", post.ChannelId, post.Message)
						}
					}
				})
			}
		}
	}
}

func TestChangingEmptyDigestSettingInvalidatesPendingRun(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	p.config.DailySendEmpty = true
	if err := p.publishRun("daily", &state); err == nil || state.Pending != nil || api.creates != 0 {
		t.Fatalf("changed empty setting should invalidate unpublished work: err=%v state=%+v", err, state.Pending)
	}
}

func TestEmptyDigestIsDecidedPerLanguageAndUsesPublicationDate(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	p.config.DailySendEmpty = true
	p.config.SourceChannelsSV = []string{"source"}
	p.config.SourceChannelsEN = []string{"source-en"}
	api.channels["source-en"] = &model.Channel{Id: "source-en", TeamId: "team", Type: model.ChannelTypeOpen}
	now := time.Date(2026, 12, 14, 23, 58, 0, 0, time.UTC)
	slot := now.Add(5 * time.Minute)
	api.posts[state.Pending.References[0].ID].CreateAt = now.Add(-time.Hour).UnixMilli()
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	http.DefaultTransport = digestRoundTripper(func(*http.Request) (*http.Response, error) {
		content := `{"items":[{"id":"1","verdict":"current","category":"events","rank":1,"sv":{"title":"Event","text":"Summary"}}]}`
		response, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(response)))}, nil
	})
	destinations, err := digestDestinations(p.config, "daily")
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := p.prepareDigest(context.Background(), p.config, "bot", "https://chat.example", "daily", now.Add(-24*time.Hour), now, slot, destinations, destinations, "", nil)
	if err != nil || len(run.Parts) != 2 {
		t.Fatalf("unexpected run: %+v, %v", run, err)
	}
	if !strings.Contains(run.Parts[0].Message, "Summary") || strings.Contains(run.Parts[0].Message, "inga inlägg") {
		t.Fatalf("non-empty Swedish digest was replaced: %q", run.Parts[0].Message)
	}
	if !strings.Contains(run.Parts[1].Message, "Daily brief · 2026-12-15") || !strings.Contains(run.Parts[1].Message, "no items to report") {
		t.Fatalf("English empty digest has wrong content or date: %q", run.Parts[1].Message)
	}
}

func TestPrepareDigestUsesLanguageSpecificSourcesAndSwedishDictionary(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })

	p, api, _ := testDigestPlugin(t)
	p.config.SourceChannelsSV = []string{"source-sv"}
	p.config.SourceChannelsEN = []string{"source-en"}
	p.config.Dictionary = "Specialized Swedish vocabulary"
	for _, channelID := range []string{"source-sv", "source-en"} {
		api.channels[channelID] = &model.Channel{Id: channelID, TeamId: "team", Type: model.ChannelTypeOpen}
	}
	now := time.Now()
	swedish := &model.Post{Id: model.NewId(), ChannelId: "source-sv", CreateAt: now.Add(-time.Hour).UnixMilli(), Message: "@channel Svensk källa"}
	english := &model.Post{Id: model.NewId(), ChannelId: "source-en", CreateAt: now.Add(-time.Hour).UnixMilli(), Message: "@channel English source"}
	api.posts[swedish.Id], api.posts[english.Id] = swedish, english
	destinations, err := digestDestinations(p.config, "daily")
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	http.DefaultTransport = digestRoundTripper(func(request *http.Request) (*http.Response, error) {
		requests++
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Messages) != 2 {
			t.Fatalf("unexpected Mistral messages: %+v", payload.Messages)
		}
		system, user := payload.Messages[0].Content, payload.Messages[1].Content
		language, source, otherSource, dictionary := "sv", "Svensk källa", "English source", true
		if requests == 2 {
			language, source, otherSource, dictionary = "en", "English source", "Svensk källa", true
		}
		if !strings.Contains(user, source) || strings.Contains(user, otherSource) {
			t.Errorf("%s request included wrong sources: %s", language, user)
		}
		otherLanguage := "en"
		if language == "en" {
			otherLanguage = "sv"
		}
		if !strings.Contains(system, `"`+language+`":{"title"`) || strings.Contains(system, `"`+otherLanguage+`":{"title"`) {
			t.Errorf("%s request had the wrong response language contract: %s", language, system)
		}
		if strings.Contains(system, "Specialized Swedish vocabulary") != dictionary {
			t.Errorf("unexpected dictionary in %s prompt: %s", language, system)
		}
		if !strings.Contains(user, "without translating") {
			t.Errorf("language-specific prompt did not discourage unnecessary translation: %s", user)
		}
		content := fmt.Sprintf(`{"items":[{"id":"1","verdict":"current","category":"misc","rank":1,"%s":{"title":"Title","text":"Summary"}}]}`, language)
		response, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(response)))}, nil
	})

	run, _, err := p.prepareDigest(context.Background(), p.config, "bot", "https://chat.example", "daily", now.Add(-24*time.Hour), now, now, destinations, destinations, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || len(run.Parts) != 2 {
		t.Fatalf("got %d requests and %d parts, want two language-specific generations", requests, len(run.Parts))
	}
	for _, part := range run.Parts {
		if !strings.Contains(part.Message, "Summary") {
			t.Errorf("missing generated summary in %s destination: %s", part.ChannelID, part.Message)
		}
	}
}

func TestDisablingDuringGenerationDoesNotQueueOrPublish(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	for _, change := range []string{"destination", "feature"} {
		t.Run(change, func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			p.config.DailyEN = ""
			now := time.Now()
			setDigestScheduleBefore(p, "daily", now)
			if err := p.writeState("daily", digestState{Slot: 1, Through: now.Add(-24 * time.Hour).UnixMilli()}); err != nil {
				t.Fatal(err)
			}
			source := api.posts[state.Pending.References[0].ID]
			source.CreateAt = now.Add(-time.Hour).UnixMilli()
			http.DefaultTransport = digestRoundTripper(func(*http.Request) (*http.Response, error) {
				p.mu.Lock()
				if change == "feature" {
					p.config.Enabled = false
				} else {
					p.config.DailySV = ""
				}
				p.mu.Unlock()
				content := `{"items":[{"id":"1","verdict":"current","category":"misc","rank":1,"sv":{"title":"Title","text":"Summary"}}]}`
				response, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(response)))}, nil
			})
			if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", now); err == nil {
				t.Fatal("a disabled digest must stop after the in-flight request")
			}
			if stored, err := p.readState("daily"); err != nil || stored.Pending != nil || api.creates != 0 {
				t.Fatal("a disabled digest must not queue or publish")
			}
		})
	}
}

func TestCollectionAndFeedbackWithoutBotChannelPermissions(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	now := time.Date(2026, 12, 13, 17, 23, 0, 0, time.UTC)
	api.posts[state.Pending.References[0].ID].CreateAt = now.Add(-time.Hour).UnixMilli()
	recent, err := p.collectRecent(p.config, "bot", "daily", "sv", now.Add(-24*time.Hour), now)
	if err != nil || len(recent) != 1 {
		t.Fatalf("collect public posts without bot membership: %v, %d candidates", err, len(recent))
	}

	linked := &model.Post{Id: model.NewId(), ChannelId: "linked-private", Message: "Private announcement"}
	api.channels[linked.ChannelId] = &model.Channel{Id: linked.ChannelId, TeamId: "team", Type: model.ChannelTypePrivate}
	api.posts[linked.Id] = linked
	item := &model.Post{Id: model.NewId(), ChannelId: "current", UserId: "editor", Message: "2026-12-13 daily\n\nhttps://chat.example/team/pl/" + linked.Id}
	api.posts[item.Id] = item
	current, err := p.collectCurrent(p.config, "bot", "https://chat.example", "daily", now)
	if err != nil || len(current) != 1 || current[0].RootID != linked.Id {
		t.Fatalf("collect current information without bot membership: %v, candidates=%+v", err, current)
	}
	if api.creates != 1 || api.created[0].UserId != "sv-bot" {
		t.Fatal("expected current-information feedback from the Swedish bot")
	}
}

func TestCollectCurrentSkipsMalformedItems(t *testing.T) {
	p, api, _ := testDigestPlugin(t)
	now := time.Date(2026, 12, 13, 17, 23, 0, 0, time.UTC)
	messages := []string{
		"Not a scheduled item",
		"2026-02-31\nTitle\nDetails",
		"2026-12-13\nhttps://other.example/team/pl/" + model.NewId(),
		"2026-12-13\nMissing text",
		"2026-12-13 daily\nValid title\nValid details",
	}
	for i, message := range messages {
		id := fmt.Sprintf("item-%d", i)
		api.posts[id] = &model.Post{Id: id, ChannelId: "current", UserId: "editor", Message: message, CreateAt: int64(i)}
	}
	current, err := p.collectCurrent(p.config, "bot", "https://chat.example", "daily", now)
	if err != nil || len(current) != 1 || current[0].ID != "current:item-4" || current[0].Text != "Valid details" {
		t.Fatalf("unexpected current items: %+v, %v", current, err)
	}
	if len(api.created) != len(messages) {
		t.Fatalf("expected feedback for all items, got %d", len(api.created))
	}
	for i, feedback := range api.created {
		if feedback.RootId != fmt.Sprintf("item-%d", i) || strings.Contains(feedback.Message, "Invalid item (skipped)") != (i < len(messages)-1) {
			t.Errorf("unexpected feedback for item %d: %+v", i, feedback)
		}
	}
}

func TestCollectCurrentSkipsUnusableLinkedPosts(t *testing.T) {
	p, api, _ := testDigestPlugin(t)
	now := time.Date(2026, 12, 13, 17, 23, 0, 0, time.UTC)
	deleted := &model.Post{Id: model.NewId(), ChannelId: "source", DeleteAt: 1, Message: "Deleted"}
	missingID := model.NewId()
	api.posts[deleted.Id] = deleted
	for i, id := range []string{deleted.Id, missingID} {
		itemID := fmt.Sprintf("item-%d", i)
		api.posts[itemID] = &model.Post{Id: itemID, ChannelId: "current", UserId: "editor", Message: "2026-12-13\nhttps://chat.example/team/pl/" + id}
	}
	api.posts["valid"] = &model.Post{Id: "valid", ChannelId: "current", UserId: "editor", Message: "2026-12-13\nTitle\nDetails"}
	current, err := p.collectCurrent(p.config, "bot", "https://chat.example", "daily", now)
	if err != nil || len(current) != 1 || current[0].ID != "current:valid" {
		t.Fatalf("unexpected current items: %+v, %v", current, err)
	}
}

func TestCollectCurrentAllowsLinksWithinCurrentChannel(t *testing.T) {
	p, api, _ := testDigestPlugin(t)
	linked := &model.Post{Id: model.NewId(), ChannelId: "current", UserId: "editor", Message: "Internal announcement"}
	api.posts[linked.Id] = linked
	api.posts["item"] = &model.Post{Id: "item", ChannelId: "current", UserId: "editor", Message: "2026-12-13\nhttps://chat.example/team/pl/" + linked.Id}
	current, err := p.collectCurrent(p.config, "bot", "https://chat.example", "daily", time.Date(2026, 12, 13, 17, 23, 0, 0, time.UTC))
	if err != nil || len(current) != 1 || current[0].RootID != linked.Id || current[0].ChannelID != "current" {
		t.Fatalf("unexpected current items: %+v, %v", current, err)
	}
}

func TestMalformedCurrentItemFeedbackFailureIsReported(t *testing.T) {
	p, api, _ := testDigestPlugin(t)
	api.posts["invalid"] = &model.Post{Id: "invalid", ChannelId: "current", UserId: "editor", Message: "invalid"}
	api.failAfter = true
	if _, err := p.collectCurrent(p.config, "bot", "https://chat.example", "daily", time.Now()); err == nil {
		t.Fatal("feedback failure should be reported")
	}
}

func TestPublishRunRechecksSourceAndEnabled(t *testing.T) {
	for _, change := range []string{"private", "edit", "disabled"} {
		t.Run(change, func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			switch change {
			case "private":
				api.channels["source"].Type = model.ChannelTypePrivate
			case "edit":
				api.posts[state.Pending.References[0].ID].UpdateAt++
			case "disabled":
				p.config.Enabled = false
			}
			if err := p.publishRun("daily", &state); err == nil || api.creates != 0 {
				t.Fatalf("unsafe publication: error=%v creates=%d", err, api.creates)
			}
		})
	}
}

func TestDeletedPendingSourceRegeneratesWithoutReportingFailure(t *testing.T) {
	for _, mode := range []string{"not-found", "deleted"} {
		t.Run(mode, func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			id := state.Pending.References[0].ID
			if mode == "not-found" {
				delete(api.posts, id)
			} else {
				api.posts[id].DeleteAt = 1
			}
			if err := p.writeState("daily", state); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			setDigestScheduleBefore(p, "daily", now)
			if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", now); err != nil {
				t.Fatalf("deleted source caused a failure: %v", err)
			}
			saved, err := p.readState("daily")
			if err != nil || saved.Pending != nil || saved.Through != 0 || api.creates != 0 {
				t.Fatalf("invalid run not safely cleared: %+v, %v", saved, err)
			}
			if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", now); err != nil {
				t.Fatalf("regeneration failed: %v", err)
			}
			saved, err = p.readState("daily")
			if err != nil || saved.Pending != nil || saved.Through != now.UnixMilli() || api.creates != 0 {
				t.Fatalf("regenerated empty digest did not advance: %+v, %v", saved, err)
			}
		})
	}
}

func TestSourceDeletedDuringGenerationIsRegenerated(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	now := time.Now()
	setDigestScheduleBefore(p, "daily", now)
	source := api.posts[state.Pending.References[0].ID]
	source.CreateAt = now.Add(-time.Hour).UnixMilli()
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	http.DefaultTransport = digestRoundTripper(func(*http.Request) (*http.Response, error) {
		delete(api.posts, source.Id)
		content := `{"items":[{"id":"1","verdict":"current","category":"misc","rank":1,"sv":{"title":"Title","text":"Summary"},"en":{"title":"Title","text":"Summary"}}]}`
		response, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(response)))}, nil
	})
	for i := 0; i < 2; i++ {
		if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", now); err != nil {
			t.Fatalf("cycle %d: %v", i, err)
		}
	}
	saved, err := p.readState("daily")
	if err != nil || saved.Pending != nil || saved.Through != now.UnixMilli() || api.creates != 0 {
		t.Fatalf("deleted source was not safely excluded: %+v, %v", saved, err)
	}
}

func TestDeletedSourceAfterPartialPublicationRequiresReview(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	part := &state.Pending.Parts[0]
	post := &model.Post{Id: model.NewId(), UserId: part.UserID, ChannelId: part.ChannelID, Message: part.Message}
	post.AddProp(digestPartProperty, part.ID)
	api.posts[post.Id] = post
	part.PostID = post.Id
	state.Pending.Parts = append(state.Pending.Parts, digestPart{
		ID: model.NewId(), UserID: "en-bot", ChannelID: "daily-en", Message: "english digest",
	})
	delete(api.posts, state.Pending.References[0].ID)
	if err := p.writeState("daily", state); err != nil {
		t.Fatal(err)
	}
	if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", time.Now()); err == nil || !strings.Contains(err.Error(), "partially published") {
		t.Fatalf("partial publication must require review: %v", err)
	}
	saved, err := p.readState("daily")
	if err != nil || saved.Pending == nil || saved.Pending.Parts[0].PostID != post.Id || api.creates != 0 {
		t.Fatalf("partial publication not preserved: %+v, %v", saved, err)
	}
}

func TestSourceLookupFailureIsReported(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	id := state.Pending.References[0].ID
	api.postErrors = map[string]*model.AppError{id: model.NewAppError("GetPost", "failure", nil, "", http.StatusInternalServerError)}
	state.Pending.Slot = time.Now().Add(-time.Minute).UnixMilli()
	if err := p.writeState("daily", state); err != nil {
		t.Fatal(err)
	}
	if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", time.Now()); err == nil {
		t.Fatal("server error must not be treated as a deleted source")
	}
}

func TestCaptureReferencesDistinguishesDeletedFromFailedLookups(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			id := state.Pending.References[0].ID
			api.postErrors = map[string]*model.AppError{id: model.NewAppError("GetPost", "failure", nil, "", status)}
			candidates := []digestCandidate{{Messages: []digestMessage{{ID: id, Text: "original"}}}}
			_, err := p.captureReferences(candidates, "https://chat.example", time.UTC)
			if err == nil || errors.Is(err, errDigestSourceDeleted) != (status == http.StatusNotFound) {
				t.Fatalf("status %d produced %v", status, err)
			}
		})
	}
}

func TestCollectRecentSkipsRepliesToDeletedRoots(t *testing.T) {
	for _, mode := range []string{"not-found", "deleted"} {
		t.Run(mode, func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			now := time.Now()
			source := api.posts[state.Pending.References[0].ID]
			source.CreateAt = now.Add(-time.Hour).UnixMilli()
			rootID := model.NewId()
			api.posts["reply"] = &model.Post{Id: "reply", RootId: rootID, ChannelId: "source", CreateAt: now.Add(-time.Minute).UnixMilli(), Message: "@channel update"}
			if mode == "deleted" {
				api.posts[rootID] = &model.Post{Id: rootID, ChannelId: "source", DeleteAt: 1}
			}
			candidates, err := p.collectRecent(p.config, "bot", "daily", "sv", now.Add(-24*time.Hour), now)
			if err != nil || len(candidates) != 1 || candidates[0].RootID != source.Id {
				t.Fatalf("unexpected candidates: %+v, %v", candidates, err)
			}
		})
	}
}

func TestCollectRecentReportsRootLookupFailure(t *testing.T) {
	p, api, _ := testDigestPlugin(t)
	now := time.Now()
	rootID := model.NewId()
	api.posts["reply"] = &model.Post{Id: "reply", RootId: rootID, ChannelId: "source", CreateAt: now.Add(-time.Minute).UnixMilli(), Message: "@channel update"}
	api.postErrors = map[string]*model.AppError{rootID: model.NewAppError("GetPost", "failure", nil, "", http.StatusInternalServerError)}
	if _, err := p.collectRecent(p.config, "bot", "daily", "sv", now.Add(-24*time.Hour), now); err == nil {
		t.Fatal("server error must not be treated as a deleted root")
	}
}

func TestInvalidPendingRunsReconcileBeforeRecovery(t *testing.T) {
	for _, posted := range []int{0, 1, 2} {
		t.Run(fmt.Sprintf("%d-posted", posted), func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			state.Pending.Parts = append(state.Pending.Parts, digestPart{
				ID: model.NewId(), UserID: "en-bot", ChannelID: "daily-en", Message: "english digest",
			})
			for i := 0; i < posted; i++ {
				part := &state.Pending.Parts[i]
				post := &model.Post{Id: model.NewId(), UserId: part.UserID, ChannelId: part.ChannelID, Message: part.Message}
				post.AddProp(digestPartProperty, part.ID)
				api.posts[post.Id] = post
				part.PostID = post.Id
			}
			api.posts[state.Pending.References[0].ID].UpdateAt++
			err := p.publishRun("daily", &state)
			if api.creates != 0 {
				t.Fatal("invalid work must not publish")
			}
			switch posted {
			case 0:
				if err == nil || state.Pending != nil {
					t.Fatalf("unpublished work should be cleared: %v %+v", err, state.Pending)
				}
			case 1:
				if err == nil || state.Pending == nil || state.Pending.Parts[0].PostID == "" || state.Pending.Parts[1].PostID != "" {
					t.Fatalf("partial work should be preserved: %v %+v", err, state.Pending)
				}
			case 2:
				if err != nil || state.Pending.Parts[0].PostID == "" || state.Pending.Parts[1].PostID == "" {
					t.Fatalf("completed work should be reconciled: %v %+v", err, state.Pending)
				}
			}
		})
	}
}

func TestEmptyPendingRunRechecksEnabledAndReferences(t *testing.T) {
	for _, change := range []string{"disabled", "edit"} {
		t.Run(change, func(t *testing.T) {
			p, api, state := testDigestPlugin(t)
			state.Pending.Parts = nil
			if change == "disabled" {
				p.config.Enabled = false
			} else {
				api.posts[state.Pending.References[0].ID].UpdateAt++
			}
			if err := p.publishRun("daily", &state); err == nil {
				t.Fatal("invalid empty run must not advance its checkpoint")
			}
			if change == "disabled" && state.Pending == nil {
				t.Fatal("disabled work must remain paused")
			}
		})
	}
}

func TestFirstEnabledRunWaitsForNextScheduledSlot(t *testing.T) {
	p, api, _ := testDigestPlugin(t)
	now := time.Now()
	p.config.DailyTime = "00:00"
	if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", now); err != nil {
		t.Fatal(err)
	}
	if api.creates != 0 {
		t.Fatal("a newly enabled digest must not publish before its next scheduled slot")
	}
	state, err := p.readState("daily")
	if err != nil || state.Slot == 0 || state.Pending != nil {
		t.Fatalf("expected initialized state, got %+v: %v", state, err)
	}
}

func TestFailedGenerationWaitsForNextSlot(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	for _, cadence := range []string{"daily", "weekly"} {
		t.Run(cadence, func(t *testing.T) {
			p, api, existing := testDigestPlugin(t)
			now := time.Date(2026, 12, 14, 12, 10, 0, 0, time.UTC)
			p.config.DailyTime, p.config.WeeklyDay, p.config.WeeklyTime = "12:15", "monday", "12:15"
			previous := now.Add(-time.Hour)
			if err := p.writeState(cadence, digestState{Slot: previous.UnixMilli(), Through: previous.UnixMilli()}); err != nil {
				t.Fatal(err)
			}
			api.posts[existing.Pending.References[0].ID].CreateAt = now.Add(-30 * time.Minute).UnixMilli()
			requests := 0
			http.DefaultTransport = digestRoundTripper(func(*http.Request) (*http.Response, error) {
				requests++
				state, err := p.readState(cadence)
				if err != nil || state.GenerationSlot == 0 {
					t.Fatalf("generation not reserved before request: %+v, %v", state, err)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"{\"items\":[invalid]}"}}]}`))}, nil
			})
			if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", cadence, now); err == nil || requests != 2 {
				t.Fatalf("expected one retry, requests=%d error=%v", requests, err)
			}
			state, err := p.readState(cadence)
			if err != nil || state.GenerationSlot == 0 || state.Through != previous.UnixMilli() || state.Pending != nil {
				t.Fatalf("failed attempt not saved safely: %+v, %v", state, err)
			}
			for _, at := range []time.Time{now.Add(time.Minute), now.Add(5 * time.Minute), now.Add(time.Hour)} {
				if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", cadence, at); err != nil || requests != 2 {
					t.Fatalf("retried within the same slot: requests=%d error=%v", requests, err)
				}
			}
			next := now.AddDate(0, 0, 1)
			if cadence == "weekly" {
				next = now.AddDate(0, 0, 7)
			}
			api.posts[existing.Pending.References[0].ID].CreateAt = next.Add(-30 * time.Minute).UnixMilli()
			if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", cadence, next); err == nil || requests != 4 {
				t.Fatalf("next slot did not try once plus one retry: requests=%d error=%v", requests, err)
			}
		})
	}
}

func TestCancelledGenerationReleasesSlotReservation(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	p, api, existing := testDigestPlugin(t)
	now := time.Date(2026, 12, 14, 12, 10, 0, 0, time.UTC)
	p.config.DailyTime = "12:15"
	previous := now.Add(-time.Hour)
	if err := p.writeState("daily", digestState{Slot: previous.UnixMilli(), Through: previous.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	api.posts[existing.Pending.References[0].ID].CreateAt = now.Add(-30 * time.Minute).UnixMilli()
	ctx, cancel := context.WithCancel(context.Background())
	requests := 0
	http.DefaultTransport = digestRoundTripper(func(request *http.Request) (*http.Response, error) {
		requests++
		cancel()
		return nil, request.Context().Err()
	})
	if err := p.processCadence(ctx, p.config, "bot", "https://chat.example", "daily", now); err != nil || requests != 1 {
		t.Fatalf("cancellation should end quietly: requests=%d error=%v", requests, err)
	}
	state, err := p.readState("daily")
	if err != nil || state.GenerationSlot != 0 || state.Pending != nil {
		t.Fatalf("cancelled generation kept its slot reservation: %+v, %v", state, err)
	}
}

func TestDigestIsGeneratedBeforeButPublishedAtScheduledTime(t *testing.T) {
	p, api, _ := testDigestPlugin(t)
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		t.Fatal(err)
	}
	p.config.DailyTime = "17:23"
	p.config.WeeklySV, p.config.WeeklyEN = "", ""
	now := time.Now().In(location)
	publication := time.Date(now.Year(), now.Month(), now.Day(), 17, 23, 0, 0, location)
	if !now.Before(publication) {
		publication = publication.AddDate(0, 0, 1)
	}
	generation := publication.Add(-5 * time.Minute)
	previousSlot, err := latestDigestSlot("daily", p.config.DailyTime, "", "", generation, location)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.writeState("daily", digestState{Slot: previousSlot.UnixMilli(), Through: generation.Add(-24 * time.Hour).UnixMilli()}); err != nil {
		t.Fatal(err)
	}

	if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", generation); err != nil {
		t.Fatal(err)
	}
	state, err := p.readState("daily")
	if err != nil || state.Pending == nil || state.Pending.Slot != publication.UnixMilli() || api.creates != 0 {
		t.Fatalf("digest was not prepared ahead of publication: state=%+v creates=%d err=%v", state, api.creates, err)
	}
	state.Pending.Parts = []digestPart{{ID: model.NewId(), UserID: "sv-bot", ChannelID: "daily-sv", Message: "digest"}}
	if err := p.writeState("daily", state); err != nil {
		t.Fatal(err)
	}

	if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", publication.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	state, err = p.readState("daily")
	if err != nil || state.Pending == nil || api.creates != 0 {
		t.Fatalf("digest was published before its scheduled time: state=%+v creates=%d err=%v", state, api.creates, err)
	}

	if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", publication); err != nil {
		t.Fatal(err)
	}
	state, err = p.readState("daily")
	if err != nil || state.Pending != nil || state.Slot != publication.UnixMilli() || api.creates != 1 {
		t.Fatalf("digest was not published at its scheduled time: state=%+v creates=%d err=%v", state, api.creates, err)
	}
}

func TestResetOrStaleStateDoesNotPublishMissedSlot(t *testing.T) {
	for name, initial := range map[string]digestState{
		"coverage reset": {Through: time.Now().Add(-24 * time.Hour).UnixMilli()},
		"stale slot":     {Slot: time.Now().Add(-72 * time.Hour).UnixMilli(), Through: time.Now().Add(-72 * time.Hour).UnixMilli()},
	} {
		t.Run(name, func(t *testing.T) {
			p, api, _ := testDigestPlugin(t)
			now := time.Now()
			setDigestScheduleBefore(p, "daily", now.Add(-2*time.Hour))
			if err := p.writeState("daily", initial); err != nil {
				t.Fatal(err)
			}
			if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", now); err != nil {
				t.Fatal(err)
			}
			state, err := p.readState("daily")
			if err != nil || api.creates != 0 || state.Pending != nil || state.Through != initial.Through || state.Slot == 0 {
				t.Fatalf("missed slot must be skipped without publishing or losing coverage: %+v creates=%d err=%v", state, api.creates, err)
			}
		})
	}
}

func TestStalePendingRunIsDiscardedUnlessStarted(t *testing.T) {
	p, api, state := testDigestPlugin(t)
	state.Pending.Slot = time.Now().Add(-3 * time.Hour).UnixMilli()
	if err := p.writeState("daily", state); err != nil {
		t.Fatal(err)
	}
	if err := p.processCadence(context.Background(), p.config, "bot", "https://chat.example", "daily", time.Now()); err != nil {
		t.Fatal(err)
	}
	stored, err := p.readState("daily")
	if err != nil || stored.Pending != nil || api.creates != 0 || stored.Slot != state.Pending.Slot {
		t.Fatalf("stale pending run must be discarded: %+v creates=%d err=%v", stored, api.creates, err)
	}
}
