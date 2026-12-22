package worker

import (
	"context"
	"sync"
)

// Group manages the lifetime of independent workers without prescribing their schedules.
type Group struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Start runs each non-nil job until ctx is cancelled or Stop is called.
func Start(ctx context.Context, jobs ...func(context.Context)) *Group {
	ctx, cancel := context.WithCancel(ctx)
	group := &Group{cancel: cancel, done: make(chan struct{})}
	var workers sync.WaitGroup
	for _, job := range jobs {
		if job == nil {
			continue
		}
		workers.Add(1)
		go func(job func(context.Context)) {
			defer workers.Done()
			job(ctx)
		}(job)
	}
	go func() {
		workers.Wait()
		close(group.done)
	}()
	return group
}

// Stop cancels the workers and waits for them to return; jobs must honour
// cancellation promptly because plugin deactivation blocks on this call.
func (g *Group) Stop() {
	if g == nil {
		return
	}
	g.cancel()
	<-g.done
}

func (g *Group) Done() <-chan struct{} {
	return g.done
}
