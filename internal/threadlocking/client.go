// Package threadlocking defines the moderation inter-plugin contract.
package threadlocking

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/httputil"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	PluginID = "se.fysiksektionen.mattermost.moderation"
	Path     = "/internal/v2/thread-locking"
	Version  = 2
)

type Request struct {
	Version int    `json:"version"`
	PostID  string `json:"post_id"`
	Locked  *bool  `json:"locked"`
}

type Response struct {
	Version int    `json:"version"`
	RootID  string `json:"root_id"`
	Changed bool   `json:"changed"`
}

// Set changes thread locking using the caller plugin's configured authority.
func Set(api plugin.API, postID string, locked bool) (*Response, error) {
	if !model.IsValidId(postID) {
		return nil, fmt.Errorf("invalid thread locking post ID")
	}
	data, err := json.Marshal(Request{Version: Version, PostID: postID, Locked: &locked})
	if err != nil {
		return nil, fmt.Errorf("encode thread locking request: %w", err)
	}
	request, err := http.NewRequest(http.MethodPost, "/"+PluginID+Path, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("create thread locking request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response := api.PluginHTTP(request)
	if response == nil {
		return nil, fmt.Errorf("moderation plugin unavailable: no response")
	}
	if response.Body == nil {
		return nil, fmt.Errorf("moderation plugin returned no body (HTTP %d)", response.StatusCode)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("thread locking request failed or outcome is unknown (HTTP %d)", response.StatusCode)
	}
	var result struct {
		Version int    `json:"version"`
		RootID  string `json:"root_id"`
		Changed *bool  `json:"changed"`
	}
	if err := httputil.DecodeValue(io.LimitReader(response.Body, 4096), &result); err != nil {
		return nil, fmt.Errorf("invalid thread locking response: %w", err)
	}
	if result.Version != Version || !model.IsValidId(result.RootID) || result.Changed == nil {
		return nil, fmt.Errorf("incompatible thread locking response")
	}
	return &Response{Version: result.Version, RootID: result.RootID, Changed: *result.Changed}, nil
}
