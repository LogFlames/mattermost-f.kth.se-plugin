package mistral

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// ModelSettings supports both a model ID string and structured settings.
type ModelSettings struct {
	ID              string `json:"id"`
	ReasoningEffort string `json:"reasoning_effort"`
}

func (s *ModelSettings) UnmarshalJSON(data []byte) error {
	var id string
	if json.Unmarshal(data, &id) == nil {
		*s = ModelSettings{ID: id}
		return nil
	}
	type settings ModelSettings
	return json.Unmarshal(data, (*settings)(s))
}

// Model describes a chat-completion model returned by the Mistral API.
type Model struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	MaxContextLength int      `json:"max_context_length"`
	Aliases          []string `json:"aliases"`
	Capabilities     struct {
		CompletionChat bool `json:"completion_chat"`
		Reasoning      bool `json:"reasoning"`
		Vision         bool `json:"vision"`
	} `json:"capabilities"`
	ReasoningEfforts []string        `json:"reasoning_efforts"`
	Pricing          json.RawMessage `json:"pricing,omitempty"`
	Cost             json.RawMessage `json:"cost,omitempty"`
}

// defaultReasoningEffort is sent when a saved selection has no explicit effort.
func defaultReasoningEffort(model string) string {
	if model == "mistral-large-4" || model == "mistral-large-4-0" {
		return "low"
	}
	return ""
}

func mistralReasoningEfforts(name string) []string {
	switch name {
	case "mistral-large-4", "mistral-large-4-0":
		return []string{"low", "medium", "high"}
	case "mistral-small-2603", "mistral-medium-latest", "mistral-medium-3-5", "mistral-medium-3.5", "mistral-medium-2604":
		return []string{"none", "high"}
	case "zai-glm-5-3":
		return []string{"low", "high", "max"}
	default:
		return []string{}
	}
}

func (c *Client) Models(ctx context.Context) ([]Model, error) {
	if strings.TrimSpace(c.apiKey) == "" {
		return nil, fmt.Errorf("Save the Mistral API key before loading models.")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(c.apiURL, "/chat/completions")+"/models", nil)
	if err != nil {
		return nil, fmt.Errorf("Could not create the Mistral models request.")
	}
	request.Header.Set("Authorization", "Bearer "+c.apiKey)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("Could not reach Mistral to load models.")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Mistral model lookup failed (HTTP %d). Check the saved API key and try again.", response.StatusCode)
	}
	var result struct {
		Data []Model `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("Could not read Mistral's model list.")
	}
	models := []Model{}
	for _, m := range result.Data {
		if !m.Capabilities.CompletionChat {
			continue
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		m.ReasoningEfforts = mistralReasoningEfforts(name)
		models = append(models, m)
	}
	slices.SortFunc(models, func(a, b Model) int { return strings.Compare(a.ID, b.ID) })
	return models, nil
}
