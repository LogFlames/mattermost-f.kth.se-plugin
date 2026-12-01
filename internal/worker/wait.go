package worker

import (
	"context"
	"time"
)

// Wait returns whether the worker was woken and whether it should continue.
func Wait(ctx context.Context, wake <-chan struct{}, delay time.Duration) (bool, bool) {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false, false
	case <-wake:
		return true, true
	case <-timer.C:
		return false, true
	}
}
