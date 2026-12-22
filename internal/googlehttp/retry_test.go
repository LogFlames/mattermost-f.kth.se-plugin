package googlehttp

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestRetryDelay(t *testing.T) {
	for _, tc := range []struct {
		retryNumber int
		want        time.Duration
	}{
		{1, 500 * time.Millisecond},
		{2, time.Second},
		{3, 2 * time.Second},
		{4, 4 * time.Second},
		{5, 4 * time.Second},
	} {
		if got := retryDelay(tc.retryNumber, "", time.Now()); got != tc.want {
			t.Errorf("retry %d delay = %s; want %s", tc.retryNumber, got, tc.want)
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	if got := retryDelay(1, "3", now); got != 3*time.Second {
		t.Errorf("Retry-After seconds = %s; want 3s", got)
	}
	if got := retryDelay(1, now.Add(2*time.Second).Format(http.TimeFormat), now); got != 2*time.Second {
		t.Errorf("Retry-After date = %s; want 2s", got)
	}
	for _, retryAfter := range []string{"60", now.Add(time.Minute).Format(http.TimeFormat), "9223372036854775807"} {
		if got := retryDelay(1, retryAfter, now); got != maxRetryDelay {
			t.Errorf("Retry-After %q delay = %s; want capped delay %s", retryAfter, got, maxRetryDelay)
		}
	}
}

func TestDoWithRetry(t *testing.T) {
	for _, tc := range []struct {
		name         string
		replaySafe   bool
		statuses     []int
		wantAttempts int
		wantStatus   int
	}{
		{"replays 408 and 429 when safe", true, []int{http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusOK}, 3, http.StatusOK},
		{"replays 5xx when safe", true, []int{http.StatusServiceUnavailable, http.StatusBadGateway, http.StatusOK}, 3, http.StatusOK},
		{"does not retry 403", true, []int{http.StatusForbidden, http.StatusOK}, 1, http.StatusForbidden},
		{"stops after five attempts", true, []int{503, 503, 503, 503, 503, http.StatusOK}, 5, 503},
		{"retries unprocessed 429 when unsafe", false, []int{http.StatusTooManyRequests, http.StatusOK}, 2, http.StatusOK},
		{"does not replay possibly applied 5xx when unsafe", false, []int{http.StatusServiceUnavailable, http.StatusOK}, 1, http.StatusServiceUnavailable},
		{"does not replay possibly applied 408 when unsafe", false, []int{http.StatusRequestTimeout, http.StatusOK}, 1, http.StatusRequestTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := 0
			transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
				attempts++
				body, err := io.ReadAll(request.Body)
				if err != nil {
					return nil, err
				}
				if string(body) != "request body" {
					t.Errorf("attempt %d body = %q", attempts, body)
				}
				header := make(http.Header)
				header.Set("Retry-After", "0")
				return &http.Response{
					StatusCode: tc.statuses[min(attempts-1, len(tc.statuses)-1)],
					Body:       io.NopCloser(strings.NewReader("response")), Header: header, Request: request,
				}, nil
			})
			request, err := http.NewRequest(http.MethodPost, "https://example.test", strings.NewReader("request body"))
			if err != nil {
				t.Fatal(err)
			}
			response, err := doWithRetry(&http.Client{Transport: transport}, request, tc.replaySafe)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if attempts != tc.wantAttempts || response.StatusCode != tc.wantStatus {
				t.Fatalf("attempts=%d status=%d; want attempts=%d status=%d", attempts, response.StatusCode, tc.wantAttempts, tc.wantStatus)
			}
		})
	}
}
