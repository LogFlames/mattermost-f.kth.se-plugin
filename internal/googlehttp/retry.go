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
	MaxRetryDelay     = 4 * time.Second
)

func Retryable(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests ||
		(status >= http.StatusInternalServerError && status <= 599)
}

func RetryDelay(retryNumber int, retryAfter string, now time.Time) time.Duration {
	if retryAfter != "" {
		if seconds, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && seconds >= 0 {
			if int64(seconds) > int64((1<<63-1)/int64(time.Second)) {
				return MaxRetryDelay
			}
			return min(time.Duration(seconds)*time.Second, MaxRetryDelay)
		}
		if retryAt, err := http.ParseTime(retryAfter); err == nil {
			if delay := retryAt.Sub(now); delay > 0 {
				return min(delay, MaxRetryDelay)
			}
			return 0
		}
	}

	delay := initialRetryDelay
	for i := 1; i < retryNumber; i++ {
		if delay >= MaxRetryDelay/2 {
			return MaxRetryDelay
		}
		delay *= 2
	}
	return min(delay, MaxRetryDelay)
}

func DoWithRetry(client *http.Client, request *http.Request) (*http.Response, error) {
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
		if !Retryable(response.StatusCode) || attempt == maxAttempts {
			return response, nil
		}

		delay := RetryDelay(attempt, response.Header.Get("Retry-After"), time.Now())
		_ = response.Body.Close()
		if delay <= 0 {
			continue
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-request.Context().Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return nil, request.Context().Err()
		}
	}
	return nil, fmt.Errorf("Google HTTP request exhausted retries")
}
