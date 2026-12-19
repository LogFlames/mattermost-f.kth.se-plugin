package defaultchannels

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/plugin"
)

type testAPI struct {
	plugin.API
	response *http.Response
	request  *http.Request
}

func (a *testAPI) PluginHTTP(request *http.Request) *http.Response {
	a.request = request
	return a.response
}

func TestDefaultChannelsContract(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		ok     bool
	}{
		{"valid", http.StatusOK, `{"version":1,"channel_ids":["id"]}`, true},
		{"disabled", http.StatusNotFound, `not found`, false},
		{"incompatible", http.StatusOK, `{"version":2,"channel_ids":[]}`, false},
		{"missing list", http.StatusOK, `{"version":1}`, false},
		{"trailing data", http.StatusOK, `{"version":1,"channel_ids":[]} {}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &testAPI{response: &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body))}}
			defaults, err := GetDefaultChannels(api)
			if (err == nil) != test.ok {
				t.Fatalf("defaults=%v err=%v", defaults, err)
			}
			if api.request.URL.Path != "/"+PluginID+Defaults || api.request.Method != http.MethodGet {
				t.Fatalf("unexpected request: %s %s", api.request.Method, api.request.URL.Path)
			}
		})
	}
	if _, err := GetDefaultChannels(&testAPI{}); err == nil {
		t.Fatal("nil response must report an unavailable dependency")
	}
}

func TestPlacementContract(t *testing.T) {
	api := &testAPI{response: &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"version":1}`))}}
	if err := QueueCategoryPlacement(api, "user", "channel"); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(api.request.Body)
	if err != nil || string(data) != `{"user_id":"user","channel_id":"channel"}` || api.request.URL.Path != "/"+PluginID+Placement {
		t.Fatalf("unexpected request: path=%s body=%s err=%v", api.request.URL.Path, data, err)
	}
	api.response = &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"version":0}`))}
	if err := QueueCategoryPlacement(api, "user", "channel"); err == nil {
		t.Fatal("incompatible acknowledgement must fail")
	}
}
