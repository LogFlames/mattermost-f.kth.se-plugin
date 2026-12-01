package worker

import (
	"context"
	"testing"
	"time"
)

func TestWait(t *testing.T) {
	t.Run("wake", func(t *testing.T) {
		wake := make(chan struct{}, 1)
		wake <- struct{}{}
		woken, ok := Wait(context.Background(), wake, time.Hour)
		if !woken || !ok {
			t.Fatalf("got woken=%t ok=%t", woken, ok)
		}
	})
	t.Run("timer", func(t *testing.T) {
		woken, ok := Wait(context.Background(), nil, 0)
		if woken || !ok {
			t.Fatalf("got woken=%t ok=%t", woken, ok)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		woken, ok := Wait(ctx, nil, time.Hour)
		if woken || ok {
			t.Fatalf("got woken=%t ok=%t", woken, ok)
		}
	})
}
