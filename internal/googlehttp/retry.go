package googlehttp

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	maxAttempts       = 5
	initialRetryDelay = 500 * time.Millisecond
	maxRetryDelay     = 4 * time.Second
)

// retryable reports whether a response may be retried. A 429 means Google did
// not process the request; other transient failures may have been applied, so
// they are retried only when replaying the request is safe.
func retryable(status int, replaySafe bool) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	return replaySafe && (status == http.StatusRequestTimeout ||
		(status >= http.StatusInternalServerError && status <= 599))
}

func idempotent(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete:
		return true
	}
	return false
}

func retryDelay(retryNumber int, retryAfter string, now time.Time) time.Duration {
	if retryAfter != "" {
		if seconds, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && seconds >= 0 {
			if int64(seconds) > int64((1<<63-1)/int64(time.Second)) {
				return maxRetryDelay
			}
			return min(time.Duration(seconds)*time.Second, maxRetryDelay)
		}
		if retryAt, err := http.ParseTime(retryAfter); err == nil {
			if delay := retryAt.Sub(now); delay > 0 {
				return min(delay, maxRetryDelay)
			}
			return 0
		}
	}

	delay := initialRetryDelay
	for i := 1; i < retryNumber; i++ {
		if delay >= maxRetryDelay/2 {
			return maxRetryDelay
		}
		delay *= 2
	}
	return min(delay, maxRetryDelay)
}

func doWithRetry(client *http.Client, request *http.Request, replaySafe bool) (*http.Response, error) {
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		attemptRequest := request
		if attempt > 1 {
			attemptRequest = request.Clone(request.Context())
			if request.Body != nil {
				if request.GetBody == nil {
					return nil, fmt.Errorf("cannot retry Google HTTP request with a non-replayable body")
				}
				body, err := request.GetBody()
				if err != nil {
					return nil, fmt.Errorf("recreate Google HTTP request body: %w", err)
				}
				attemptRequest.Body = body
			}
		}

		response, err := client.Do(attemptRequest)
		if err != nil {
			return nil, err
		}
		if !retryable(response.StatusCode, replaySafe) || attempt == maxAttempts {
			return response, nil
		}

		delay := retryDelay(attempt, response.Header.Get("Retry-After"), time.Now())
		_ = response.Body.Close()
		if delay <= 0 {
			continue
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-request.Context().Done():
			timer.Stop()
			return nil, request.Context().Err()
		}
	}
	return nil, fmt.Errorf("Google HTTP request exhausted retries")
}
