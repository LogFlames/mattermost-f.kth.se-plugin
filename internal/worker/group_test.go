package worker

import (
	"context"
	"testing"
)

func TestGroupCancelsAndWaitsForEveryWorker(t *testing.T) {
	started := make(chan struct{}, 2)
	cancelled := make(chan struct{}, 2)
	release := make(chan struct{})
	job := func(ctx context.Context) {
		started <- struct{}{}
		<-ctx.Done()
		cancelled <- struct{}{}
		<-release
	}
	group := Start(context.Background(), job, job)
	<-started
	<-started
	stopped := make(chan struct{})
	go func() {
		group.Stop()
		close(stopped)
	}()
	<-cancelled
	<-cancelled
	select {
	case <-stopped:
		t.Fatal("Stop returned before workers completed")
	default:
	}
	close(release)
	<-stopped
	select {
	case <-group.Done():
	default:
		t.Fatal("group completion was not signalled")
	}
	group.Stop()
}

func TestGroupIgnoresNilJobs(t *testing.T) {
	ran := make(chan struct{})
	group := Start(context.Background(), nil, func(context.Context) { close(ran) })
	<-ran
	group.Stop()
	var missing *Group
	missing.Stop()
}
