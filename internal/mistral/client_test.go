package mistral

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

const mistralTestModel = "ministral-14b-2512"

func TestMistralClientComplete(t *testing.T) {
	tests := []struct {
		name            string
		model           string
		savedEffort     string
		reasoningEffort string
		content         string
		want            string
	}{
		{
			name:    "string content",
			model:   mistralTestModel,
			content: `"Translated"`,
			want:    "Translated",
		},
		{
			name:            "large 4 structured content",
			model:           "mistral-large-4",
			reasoningEffort: "low",
			content:         `[{"type":"thinking","thinking":[{"type":"text","text":"Do not publish reasoning"}]},{"type":"text","text":"## Translation\n\n"},{"type":"text","text":"A café [link](https://example.com)."}]`,
			want:            "## Translation\n\nA café [link](https://example.com).",
		},
		{
			name:            "saved effort overrides model default",
			model:           "mistral-large-4",
			savedEffort:     "high",
			reasoningEffort: "high",
			content:         `"Translated"`,
			want:            "Translated",
		},
		{
			name:            "large 4 alias",
			model:           "mistral-large-4-0",
			reasoningEffort: "low",
			content:         `"Translated"`,
			want:            "Translated",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.Method != http.MethodPost {
					t.Errorf("method = %s, want POST", request.Method)
				}
				if request.Header.Get("Authorization") != "Bearer test-key" {
					t.Errorf("authorization header = %q", request.Header.Get("Authorization"))
				}

				var body struct {
					Model           string           `json:"model"`
					Messages        []mistralMessage `json:"messages"`
					ReasoningEffort *string          `json:"reasoning_effort"`
				}
				if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
					t.Fatalf("decode request: %v", err)
				}
				if body.Model != test.model {
					t.Errorf("model = %q, want %q", body.Model, test.model)
				}
				if test.reasoningEffort == "" {
					if body.ReasoningEffort != nil {
						t.Errorf("unexpected reasoning_effort: %q", *body.ReasoningEffort)
					}
				} else if body.ReasoningEffort == nil || *body.ReasoningEffort != test.reasoningEffort {
					t.Errorf("reasoning_effort = %v, want %q", body.ReasoningEffort, test.reasoningEffort)
				}
				if len(body.Messages) != 2 || body.Messages[0].Role != "system" || body.Messages[1].Content != "Translate this" {
					t.Errorf("messages = %#v", body.Messages)
				}

				writer.Header().Set("Content-Type", "application/json")
				_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":` + test.content + `}}]}`))
			}))
			defer server.Close()

			client := NewClient("test-key", ModelSettings{ID: test.model, ReasoningEffort: test.savedEffort})
			client.apiURL = server.URL

			result, err := client.Complete(context.Background(), "Instructions", "Translate this")
			if err != nil {
				t.Fatalf("Complete returned error: %v", err)
			}
			if result != test.want {
				t.Errorf("result = %q, want %q", result, test.want)
			}
		})
	}
}

func TestMistralClientCompleteErrors(t *testing.T) {
	tests := []struct {
		name       string
		apiKey     string
		statusCode int
		response   string
		wantError  string
	}{
		{
			name:      "missing API key",
			wantError: "Mistral API key is not configured",
		},
		{
			name:       "provider error",
			apiKey:     "test-key",
			statusCode: http.StatusBadRequest,
			response:   `{"error":{"message":"invalid request"}}`,
			wantError:  "Mistral rejected the request",
		},
		{
			name:       "empty completion",
			apiKey:     "test-key",
			statusCode: http.StatusOK,
			response:   `{"choices":[]}`,
			wantError:  "Mistral returned no completion",
		},
		{
			name:       "reasoning without an answer",
			apiKey:     "test-key",
			statusCode: http.StatusOK,
			response:   `{"choices":[{"message":{"content":[{"type":"thinking","thinking":[{"type":"text","text":"Not a translation"}]}]}}]}`,
			wantError:  "Mistral returned no completion",
		},
		{
			name:       "whitespace text chunks",
			apiKey:     "test-key",
			statusCode: http.StatusOK,
			response:   `{"choices":[{"message":{"content":[{"type":"text","text":" \n"},{"type":"text","text":"\t"}]}}]}`,
			wantError:  "Mistral returned no completion",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := NewClient(test.apiKey, ModelSettings{ID: mistralTestModel})
			if test.statusCode != 0 {
				server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
					writer.WriteHeader(test.statusCode)
					_, _ = writer.Write([]byte(test.response))
				}))
				defer server.Close()
				client.apiURL = server.URL
			}

			_, err := client.Complete(context.Background(), "", "")
			if err == nil || !strings.HasPrefix(err.Error(), test.wantError) {
				t.Fatalf("error = %v, want %q", err, test.wantError)
			}
		})
	}
}

func TestMistralFailureDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"gateway", 502, "error private text test-key", "Mistral rejected the request"},
		{"malformed success", 200, "error private text test-key", "Could not decode Mistral response"},
		{"json error", 400, `{"error":{"message":"private text test-key"}}`, "Mistral rejected the request"},
		{"large error", 503, strings.Repeat("x", 16380) + "test-key" + strings.Repeat("y", 1024), "Mistral rejected the request"},
		{"success", 200, `{"choices":[{"message":{"content":"Translated"}}]}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("X-Request-Id", "request-123")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client := NewClient("test-key", ModelSettings{ID: mistralTestModel})
			client.apiURL = server.URL
			logs := []map[string]any{}
			client.LogError = func(_ string, fields ...any) {
				entry := map[string]any{}
				for i := 0; i < len(fields); i += 2 {
					entry[fields[i].(string)] = fields[i+1]
				}
				logs = append(logs, entry)
			}
			text, err := client.Complete(context.Background(), "private prompt", "private message")
			if tc.want == "" {
				if err != nil || text != "Translated" || len(logs) != 0 {
					t.Fatalf("success logged or failed: %q %v %v", text, err, logs)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) || !strings.Contains(err.Error(), "request-123") || strings.Contains(err.Error(), "private text") || strings.Contains(err.Error(), "test-key") {
				t.Fatalf("unsafe or incomplete public error: %v", err)
			}
			status, ok := err.(interface{ HTTPStatus() (string, int) })
			if !ok {
				t.Fatal("response failure omitted HTTP status")
			}
			source, code := status.HTTPStatus()
			if source != "Mistral" || code != tc.status {
				t.Fatalf("status = %s %d, want Mistral %d", source, code, tc.status)
			}
			if len(logs) != 1 {
				t.Fatalf("got %d diagnostic logs", len(logs))
			}
			entry := logs[0]
			body := entry["response_body"].(string)
			if entry["status"] != tc.status || entry["content_type"] != "text/plain" || entry["request_id"] != "request-123" || len(body) > 16384 || strings.Contains(body, "test-key") {
				t.Fatalf("incorrect diagnostic: %v", entry)
			}
			wantBody := strings.ReplaceAll(tc.body, "test-key", "[REDACTED]")
			wantTruncated := len(wantBody) > 16384
			if body != wantBody[:min(len(wantBody), 16384)] || entry["truncated"] != wantTruncated {
				t.Fatal("incorrect body or truncation marker")
			}
		})
	}
}

func TestMistralPlainTextRateLimit(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(body), "retry this message") {
			t.Error("request body was not preserved")
		}
		requests++
		if requests == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("error: rate limited"))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Translated"}}]}`))
	}))
	defer server.Close()
	client := NewClient("test-key", ModelSettings{ID: mistralTestModel})
	client.apiURL = server.URL
	client.retryInterval = time.Millisecond
	text, err := client.Complete(context.Background(), "", "retry this message")
	if err != nil || text != "Translated" {
		t.Fatalf("plain-text rate limit did not recover: %q %v", text, err)
	}
}

func TestMistralRateLimitWithoutRetries(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("rate limited"))
	}))
	defer server.Close()
	client := NewClient("test-key", ModelSettings{ID: mistralTestModel})
	client.apiURL = server.URL
	client.MaxRetries = 0
	_, err := client.Complete(context.Background(), "", "message")
	if err == nil || requests != 1 || !strings.Contains(err.Error(), "after 0 retries") {
		t.Fatalf("requests=%d, error=%v", requests, err)
	}
}

func TestMistralRateLimitWaitHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		cancel()
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	client := NewClient("test-key", ModelSettings{ID: mistralTestModel})
	client.apiURL = server.URL
	client.retryInterval = time.Hour
	if _, err := client.Complete(ctx, "", "message"); !errors.Is(err, context.Canceled) || requests != 1 {
		t.Fatalf("requests=%d, error=%v", requests, err)
	}
}

func TestMistralModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected models request: %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[
			{"id":"mistral-small-latest","name":"mistral-small-2603","max_context_length":262144,"capabilities":{"completion_chat":true,"reasoning":true}},
			{"id":"mistral-large-4-0","name":"mistral-large-4","max_context_length":1048576,"capabilities":{"completion_chat":true,"reasoning":true},"pricing":{"input_per_million":2}},
			{"id":"embedding","capabilities":{"completion_chat":false}},
			{"id":"future-model","capabilities":{"completion_chat":true,"reasoning":true}}
		]}`))
	}))
	defer server.Close()
	client := NewClient("test-key", ModelSettings{})
	client.apiURL = server.URL + "/chat/completions"
	models, err := client.Models(context.Background())
	if err != nil || len(models) != 3 {
		t.Fatalf("models = %+v, error = %v", models, err)
	}
	if models[0].ID != "future-model" || len(models[0].ReasoningEfforts) != 0 ||
		models[1].MaxContextLength != 1048576 || !reflect.DeepEqual(models[1].ReasoningEfforts, []string{"low", "medium", "high"}) ||
		!reflect.DeepEqual(models[2].ReasoningEfforts, []string{"none", "high"}) || string(models[1].Pricing) != `{"input_per_million":2}` {
		t.Fatalf("incorrect model metadata: %+v", models)
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusOK} {
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte("invalid provider response containing test-key"))
		}))
		client.apiURL = provider.URL + "/chat/completions"
		_, err := client.Models(context.Background())
		provider.Close()
		if err == nil || strings.Contains(err.Error(), "test-key") || strings.Contains(err.Error(), "provider response") {
			t.Fatalf("provider error was not safely reported: %v", err)
		}
	}
}
