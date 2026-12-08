// Package teamchannels defines the server-to-server onboarding contract.
package teamchannels

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	PluginID   = "se.fysiksektionen.mattermost.team-channels"
	IdentityID = "se.fysiksektionen.mattermost.identity"
	// MessageUtilitiesID may read default channels but not request placements.
	MessageUtilitiesID = "se.fysiksektionen.mattermost.message-utilities"
	Version            = 1
	Defaults           = "/internal/v1/default-channels"
	Placement          = "/internal/v1/category-placement"
)

type DefaultChannels struct {
	Version    int      `json:"version"`
	ChannelIDs []string `json:"channel_ids"`
	Enabled    bool     `json:"enabled"`
}

type CategoryPlacement struct {
	UserID    string `json:"user_id"`
	ChannelID string `json:"channel_id"`
}

type Acknowledgement struct {
	Version int `json:"version"`
}

func call(api plugin.API, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return fmt.Errorf("encode team/channels request: %w", err)
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequest(method, "/"+PluginID+path, body)
	if err != nil {
		return fmt.Errorf("create team/channels request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response := api.PluginHTTP(request)
	if response == nil {
		return fmt.Errorf("team/channels plugin unavailable: no response")
	}
	if response.Body == nil {
		return fmt.Errorf("team/channels plugin returned an empty response (HTTP %d)", response.StatusCode)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("team/channels plugin unavailable or rejected the request (HTTP %d)", response.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 1<<20))
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("invalid team/channels response: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("invalid team/channels response: trailing data")
	}
	return nil
}

func GetDefaultChannels(api plugin.API) (*DefaultChannels, error) {
	var response DefaultChannels
	if err := call(api, http.MethodGet, Defaults, nil, &response); err != nil {
		return nil, err
	}
	if response.Version != Version || response.ChannelIDs == nil {
		return nil, fmt.Errorf("incompatible team/channels default channel response")
	}
	return &response, nil
}

func QueueCategoryPlacement(api plugin.API, userID, channelID string) error {
	var response Acknowledgement
	if err := call(api, http.MethodPost, Placement, CategoryPlacement{UserID: userID, ChannelID: channelID}, &response); err != nil {
		return err
	}
	if response.Version != Version {
		return fmt.Errorf("incompatible team/channels category placement response")
	}
	return nil
}
