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

func Start(ctx context.Context, jobs ...func(context.Context)) *Group {
	ctx, cancel := context.WithCancel(ctx)
	group := &Group{cancel: cancel, done: make(chan struct{})}
	var workers sync.WaitGroup
	workers.Add(len(jobs))
	for _, job := range jobs {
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

func (g *Group) Stop() {
	g.cancel()
	<-g.done
}

func (g *Group) Done() <-chan struct{} {
	return g.done
}
