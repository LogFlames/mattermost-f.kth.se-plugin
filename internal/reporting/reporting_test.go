package reporting

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type testAPI struct {
	plugin.API
	posts []*model.Post
	logs  []string
	fail  bool
}

func (a *testAPI) LogError(message string, fields ...any) {
	a.logs = append(a.logs, fmt.Sprint(message, fields))
}

func (a *testAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	if a.fail {
		return nil, model.NewAppError("post", "post", nil, "failed", 500)
	}
	a.posts = append(a.posts, post)
	return post, nil
}

func TestErrorReportsAreBoundedAndDoNotIncludeDetails(t *testing.T) {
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
