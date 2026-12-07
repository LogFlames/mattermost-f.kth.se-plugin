// Package threadblocking defines the message-utilities inter-plugin contract.
package threadblocking

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	PluginID = "se.fysiksektionen.mattermost.message-utilities"
	Path     = "/internal/v1/thread-blocking"
	Version  = 1
)

type Request struct {
	Version int    `json:"version"`
	PostID  string `json:"post_id"`
	Blocked *bool  `json:"blocked"`
}

type Response struct {
	Version int    `json:"version"`
	RootID  string `json:"root_id"`
	Changed bool   `json:"changed"`
}

// Set changes thread blocking using the caller plugin's configured authority.
func Set(api plugin.API, postID string, blocked bool) (*Response, error) {
	data, err := json.Marshal(Request{Version: Version, PostID: postID, Blocked: &blocked})
	if err != nil {
		return nil, fmt.Errorf("encode thread blocking request: %w", err)
	}
	request, err := http.NewRequest(http.MethodPost, "/"+PluginID+Path, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("create thread blocking request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response := api.PluginHTTP(request)
	if response == nil {
		return nil, fmt.Errorf("message utilities unavailable: no response")
	}
	if response.Body == nil {
		return nil, fmt.Errorf("message utilities returned no body (HTTP %d)", response.StatusCode)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("thread blocking request failed or outcome is unknown (HTTP %d)", response.StatusCode)
	}
	var result struct {
		Version int    `json:"version"`
		RootID  string `json:"root_id"`
		Changed *bool  `json:"changed"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 4096))
	if err := decoder.Decode(&result); err != nil {
		return nil, fmt.Errorf("invalid thread blocking response: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF || result.Version != Version || !model.IsValidId(result.RootID) || result.Changed == nil {
		return nil, fmt.Errorf("incompatible thread blocking response")
	}
	return &Response{Version: result.Version, RootID: result.RootID, Changed: *result.Changed}, nil
}
