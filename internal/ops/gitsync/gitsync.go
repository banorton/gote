package gitsync

import (
	"context"
	"time"

	"github.com/banorton/gote/internal/config"
	"github.com/banorton/gote/internal/gitsync"
	"github.com/banorton/gote/internal/ops"
)

type StatusReq struct {
	// Brief skips the git calls and reports only recorded state.
	Brief bool `json:"brief"`
}

type StatusResp struct {
	Enabled    bool       `json:"enabled"`
	Stopped    bool       `json:"stopped"`
	Error      string     `json:"error,omitempty"`
	LastCommit *time.Time `json:"last_commit,omitempty"`
	LastPush   *time.Time `json:"last_push,omitempty"`
	Branch     string     `json:"branch,omitempty"`
	Upstream   string     `json:"upstream,omitempty"`
	Ahead      int        `json:"ahead"`
	Dirty      int        `json:"dirty"`
}

func init() {
	ops.Handle("sync.run", func(ctx context.Context, env *ops.Env, _ ops.Empty) (gitsync.Result, error) {
		if !env.Cfg.Sync.Enabled {
			return gitsync.Result{}, ops.Errorf(ops.CodeInvalid, "sync is not enabled (set sync.enabled in %s)", config.Path())
		}
		r, err := gitsync.Run(ctx, env, true)
		if err != nil {
			if _, ok := err.(*ops.Error); !ok {
				err = ops.Errorf(ops.CodeConflict, "sync stopped: %v", err)
			}
		}
		return r, err
	})
	ops.Handle("sync.status", func(ctx context.Context, env *ops.Env, req StatusReq) (StatusResp, error) {
		if !env.Cfg.Sync.Enabled {
			return StatusResp{}, nil
		}
		var s gitsync.Status
		var err error
		if req.Brief {
			s.State, err = gitsync.ReadState(ctx, env)
		} else {
			s, err = gitsync.ReadStatus(ctx, env)
		}
		if err != nil {
			return StatusResp{}, err
		}
		return StatusResp{
			Enabled: true, Stopped: s.Stopped != "", Error: s.Stopped,
			LastCommit: timePtr(s.LastCommit), LastPush: timePtr(s.LastPush),
			Branch: s.Branch, Upstream: s.Upstream, Ahead: s.Ahead, Dirty: s.Dirty,
		}, nil
	})
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
