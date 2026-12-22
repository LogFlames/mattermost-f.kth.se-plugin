package reporting

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/googlehttp"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type testAPI struct {
	plugin.API
	posts []*model.Post
	logs  []string
	debug []string
	fail  bool
}

func (a *testAPI) LogError(message string, fields ...any) {
	a.logs = append(a.logs, fmt.Sprint(message, fields))
}

func (a *testAPI) LogDebug(message string, fields ...any) {
	a.debug = append(a.debug, fmt.Sprint(message, fields))
}

func (a *testAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	if a.fail {
		return nil, model.NewAppError("post", "post", nil, "failed", 500)
	}
	a.posts = append(a.posts, post)
	return post, nil
}

func TestErrorReportsAreBoundedAndDoNotIncludeRawErrors(t *testing.T) {
	api := &testAPI{}
	var reporter Reporter
	reporter.Error(api, "bot", "channel", "Sync failed", "error", "secret token")
	reporter.Error(api, "bot", "channel", "Sync failed", "error", "secret token")
	if len(api.logs) != 2 || len(api.posts) != 1 {
		t.Fatalf("got %d logs and %d posts", len(api.logs), len(api.posts))
	}
	if strings.Contains(api.posts[0].Message, "secret token") {
		t.Fatal("error details leaked into channel")
	}
}

func TestErrorReportsIncludeSafeContextAndStatus(t *testing.T) {
	api := &testAPI{}
	var reporter Reporter
	for _, group := range []string{"first@example.org", "second@example.org", "second@example.org"} {
		err := fmt.Errorf("wrapped: %w", &googlehttp.APIError{Status: http.StatusNotFound, Body: "secret token"})
		reporter.Error(api, "bot", "channel", "Sync failed", "group", group, "usergroup", "@target",
			"entry", 2, "error", err, "detail", "secret token", "channel_id", "bad` @channel")
	}
	if len(api.logs) != 3 || len(api.posts) != 2 {
		t.Fatalf("got %d logs and %d posts", len(api.logs), len(api.posts))
	}
	for i, group := range []string{"first@example.org", "second@example.org"} {
		message := api.posts[i].Message
		for _, want := range []string{group, "@target", "entry: 2", "Google API HTTP 404", "server log"} {
			if !strings.Contains(message, want) {
				t.Errorf("missing %q in %q", want, message)
			}
		}
		for _, unwanted := range []string{"secret token", "bad`", "@channel"} {
			if strings.Contains(message, unwanted) {
				t.Errorf("unexpected %q in %q", unwanted, message)
			}
		}
	}
	if !strings.Contains(api.logs[0], "secret token") {
		t.Fatal("server log lost full error")
	}
}

func TestErrorReportsIdentifyStatusSource(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&googlehttp.TokenError{Status: 401, Body: "secret"}, "Google token endpoint HTTP 401"},
		{&model.AppError{StatusCode: 403, Message: "secret"}, "Mattermost HTTP 403"},
	} {
		api := &testAPI{}
		var reporter Reporter
		reporter.Error(api, "bot", "channel", "Failed", "error", fmt.Errorf("wrapped: %w", tc.err))
		if len(api.posts) != 1 || !strings.Contains(api.posts[0].Message, tc.want) || strings.Contains(api.posts[0].Message, "secret") {
			t.Fatalf("unexpected report: %+v", api.posts)
		}
	}
}

func TestErrorReportsLimitDistinctFailures(t *testing.T) {
	api := &testAPI{}
	var reporter Reporter
	for i := 0; i < 101; i++ {
		reporter.Error(api, "bot", "channel", "Sync failed", "entry", i+1)
	}
	if len(api.logs) != 101 || len(api.posts) != 100 {
		t.Fatalf("got %d logs and %d posts", len(api.logs), len(api.posts))
	}
}

func TestReportingDeliveryFailureIsLogged(t *testing.T) {
	api := &testAPI{fail: true}
	var reporter Reporter
	reporter.Error(api, "bot", "channel", "Sync failed")
	if len(api.logs) != 2 {
		t.Fatalf("expected operation and delivery failure logs, got %v", api.logs)
	}

	if err := Audit(api, "bot", "channel", "audit"); err == nil {
		t.Fatal("audit delivery failure was not returned")
	}
}

func TestAuditLevelEnabled(t *testing.T) {
	for _, tc := range []struct {
		level string
		want  bool
	}{
		{"", false},
		{"none", false},
		{"all", true},
	} {
		if got := AuditLevelEnabled(tc.level); got != tc.want {
			t.Errorf("AuditLevelEnabled(%q) = %t, want %t", tc.level, got, tc.want)
		}
	}
}

func TestDebugWritesToServerLogNotChannel(t *testing.T) {
	api := &testAPI{}
	Debug(api, "Diagnostic", "count", 2)
	if len(api.debug) != 1 || !strings.Contains(api.debug[0], "count 2") || len(api.logs) != 0 || len(api.posts) != 0 {
		t.Fatalf("debug=%v errors=%v posts=%v", api.debug, api.logs, api.posts)
	}
}

func TestAuditAllSkipsUnselectedLevelsAndMissingChannels(t *testing.T) {
	api := &testAPI{}
	if err := AuditAll(api, "bot", "none", "channel", "message"); err != nil {
		t.Fatal(err)
	}
	if err := AuditAll(api, "bot", "all", "", "message"); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 0 {
		t.Fatalf("posted %d audit messages, want none", len(api.posts))
	}
	if err := AuditAll(api, "bot", "all", "channel", "message"); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 1 || api.posts[0].UserId != "bot" || api.posts[0].ChannelId != "channel" || api.posts[0].Message != "message" {
		t.Fatalf("unexpected audit posts: %+v", api.posts)
	}
}
