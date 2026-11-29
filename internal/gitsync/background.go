package gitsync

import (
	"context"
	"time"

	"github.com/banorton/gote/internal/index"
	"github.com/banorton/gote/internal/ops"
)

// StartBackground commits and pushes once at start and after every burst of
// note changes has been quiet for sync.commit_after. The returned func stops
// it and must run before the store is released.
func StartBackground(ctx context.Context, env *ops.Env, logf func(format string, args ...any)) (stop func()) {
	if !env.Cfg.Sync.Enabled {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	trigger := make(chan struct{}, 1)
	trigger <- struct{}{}
	unsub := env.Index.OnReconcile(func(index.Stats) {
		select {
		case trigger <- struct{}{}:
		default:
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		wasStopped := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-trigger:
			}
			timer := time.NewTimer(env.Cfg.Sync.CommitAfter)
		settle:
			for {
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-trigger:
					timer.Reset(env.Cfg.Sync.CommitAfter)
				case <-timer.C:
					break settle
				}
			}
			r, err := Run(ctx, env, false)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				logf("sync stopped: %v", err)
			case r.Skipped == SkipStopped:
				if !wasStopped {
					logf("sync is stopped; fix the cause and run gote sync")
				}
			case r.Skipped != "":
				logf("sync skipped: %s", r.Skipped)
			case r.Committed || r.Pushed > 0:
				logf("sync: committed %v, pushed %d to %s", r.Committed, r.Pushed, r.Upstream)
			}
			wasStopped = err != nil || r.Skipped == SkipStopped
		}
	}()
	return func() {
		unsub()
		cancel()
		<-done
	}
}
