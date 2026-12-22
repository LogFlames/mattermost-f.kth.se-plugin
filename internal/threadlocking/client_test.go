package threadlocking

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/plugin"
)

type contractAPI struct {
	plugin.API
	response *http.Response
	request  *http.Request
}

func (a *contractAPI) PluginHTTP(r *http.Request) *http.Response {
	a.request = r
	return a.response
}

func TestSetContract(t *testing.T) {
	rootID := strings.Repeat("a", 26)
	postID := strings.Repeat("b", 26)
	for _, tc := range []struct {
		name string
		body string
		code int
		ok   bool
	}{
		{"success", `{"version":2,"root_id":"` + rootID + `","changed":true}`, 200, true},
		{"wrong version", `{"version":1,"root_id":"` + rootID + `","changed":true}`, 200, false},
		{"trailing data", `{"version":2,"root_id":"` + rootID + `","changed":true} {}`, 200, false},
		{"missing changed", `{"version":2,"root_id":"` + rootID + `"}`, 200, false},
		{"rejected", `error`, 403, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &contractAPI{response: &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.body))}}
			result, err := Set(api, postID, true)
			if (err == nil) != tc.ok || (tc.ok && (result.RootID != rootID || !result.Changed)) {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			body, _ := io.ReadAll(api.request.Body)
			if api.request.URL.Path != "/"+PluginID+Path || !strings.Contains(string(body), `"locked":true`) || !strings.Contains(string(body), `"post_id":"`+postID+`"`) {
				t.Fatalf("request=%s body=%s", api.request.URL, body)
			}
		})
	}
}

func TestSetRejectsInvalidPostIDWithoutCallingModeration(t *testing.T) {
	api := &contractAPI{}
	if _, err := Set(api, "post", true); err == nil || api.request != nil {
		t.Fatalf("err=%v request=%v", err, api.request)
	}
}
