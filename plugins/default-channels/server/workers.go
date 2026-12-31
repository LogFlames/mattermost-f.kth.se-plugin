package main

import (
	"context"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

func (p *Plugin) startWorkers() error {
	lock, err := cluster.NewMutex(p.API, "category_worker")
	if err != nil {
		return err
	}
	p.workers = worker.Start(context.Background(),
		func(ctx context.Context) {
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					// Sidebar writes must be serialized across plugin instances.
					if err := lock.LockWithContext(ctx); err != nil {
						return
					}
					p.runCategoryJobs(ctx)
					lock.Unlock()
					p.runTownSquarePrunes(ctx)
					p.runDefaultChannelSettings(ctx)
					p.runDefaultChannelJobs(ctx)
				}
			}
		},
	)
	return nil
}

func (p *Plugin) OnDeactivate() error {
	if p.workers != nil {
		p.workers.Stop()
	}
	return nil
}
