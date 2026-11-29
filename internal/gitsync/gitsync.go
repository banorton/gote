// Package gitsync commits notes_dir and pushes it to the branch's upstream.
// It never pulls or force-pushes; any failure stops sync until a forced Run
// succeeds (ADR: notes git sync via system git, push-only).
package gitsync

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/banorton/gote/internal/ops"
)

// Skip reasons reported in Result.Skipped.
const (
	SkipStopped = "stopped"
	SkipBusy    = "merge or rebase in progress"
)

const (
	keyStopped    = "sync.stopped"
	keyLastCommit = "sync.last_commit"
	keyLastPush   = "sync.last_push"
)

type Result struct {
	Committed bool   `json:"committed"`
	Commit    string `json:"commit,omitempty"`
	Message   string `json:"message,omitempty"`
	Pushed    int    `json:"pushed"`
	Upstream  string `json:"upstream,omitempty"`
	Skipped   string `json:"skipped,omitempty"`
}

// State is what sync recorded in the store; reading it runs no git.
type State struct {
	Stopped    string
	LastCommit time.Time
	LastPush   time.Time
}

type Status struct {
	State
	Branch   string
	Upstream string
	Ahead    int
	Dirty    int
}

// mu serializes cycles in one process: the background worker and the op.
var mu sync.Mutex

// Run performs one cycle. A stopped sync is skipped unless force is set.
func Run(ctx context.Context, env *ops.Env, force bool) (Result, error) {
	mu.Lock()
	defer mu.Unlock()
	st, err := ReadState(ctx, env)
	if err != nil {
		return Result{}, err
	}
	if st.Stopped != "" && !force {
		return Result{Skipped: SkipStopped}, nil
	}
	r, err := cycle(ctx, env)
	if err != nil {
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		if serr := setMeta(ctx, env, keyStopped, err.Error()); serr != nil {
			return r, serr
		}
		return r, err
	}
	if r.Skipped == "" {
		if err := setMeta(ctx, env, keyStopped, ""); err != nil {
			return r, err
		}
	}
	return r, nil
}

type repo struct {
	dir                   string
	branch, remote, merge string
}

func (rp repo) upstream() string {
	return rp.remote + "/" + strings.TrimPrefix(rp.merge, "refs/heads/")
}

func cycle(ctx context.Context, env *ops.Env) (Result, error) {
	rp, busy, err := preflight(ctx, env.Cfg.NotesDir)
	if err != nil || busy {
		if busy {
			return Result{Skipped: SkipBusy}, nil
		}
		return Result{}, err
	}
	r := Result{Upstream: rp.upstream()}
	if _, err := git(ctx, rp.dir, "add", "-A"); err != nil {
		return r, err
	}
	if _, err := git(ctx, rp.dir, "diff", "--cached", "--quiet"); err != nil {
		var ee *gitError
		if !errors.As(err, &ee) || ee.code != 1 {
			return r, err
		}
		r.Message = message(env)
		if _, err := git(ctx, rp.dir, "commit", "-q", "-m", r.Message); err != nil {
			return r, err
		}
		sha, err := git(ctx, rp.dir, "rev-parse", "--short", "HEAD")
		if err != nil {
			return r, err
		}
		r.Committed, r.Commit = true, sha
		if err := setMeta(ctx, env, keyLastCommit, env.Now().Format(time.RFC3339)); err != nil {
			return r, err
		}
	}
	ahead, err := aheadOf(ctx, rp)
	if err != nil {
		return r, err
	}
	if ahead == 0 {
		return r, nil
	}
	if _, err := git(ctx, rp.dir, "push", "-q", rp.remote, "HEAD:"+rp.merge); err != nil {
		return r, err
	}
	r.Pushed = ahead
	return r, setMeta(ctx, env, keyLastPush, env.Now().Format(time.RFC3339))
}

// preflight resolves the branch and its upstream; busy reports an in-progress
// merge, rebase or cherry-pick, which only skips the cycle.
func preflight(ctx context.Context, notes string) (rp repo, busy bool, err error) {
	top, err := git(ctx, notes, "rev-parse", "--show-toplevel")
	if err != nil || !sameDir(top, notes) {
		return rp, false, fmt.Errorf("notes_dir %s is not the top of a git work tree", notes)
	}
	rp.dir = notes
	gitDir, err := git(ctx, notes, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return rp, false, err
	}
	for _, p := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
		if _, err := os.Stat(filepath.Join(gitDir, p)); err == nil {
			return rp, true, nil
		}
	}
	ref, err := git(ctx, notes, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return rp, false, fmt.Errorf("detached HEAD in %s: check out a branch", notes)
	}
	rp.branch = strings.TrimPrefix(ref, "refs/heads/")
	rp.remote, _ = git(ctx, notes, "config", "branch."+rp.branch+".remote")
	rp.merge, _ = git(ctx, notes, "config", "branch."+rp.branch+".merge")
	if rp.remote == "" || rp.merge == "" {
		return rp, false, fmt.Errorf("branch %s has no upstream: run git push -u <remote> %s", rp.branch, rp.branch)
	}
	return rp, false, nil
}

// aheadOf counts commits the upstream lacks. With no remote-tracking ref yet
// (never pushed or fetched) every commit on HEAD counts.
func aheadOf(ctx context.Context, rp repo) (int, error) {
	rangeSpec := "HEAD"
	if _, err := git(ctx, rp.dir, "rev-parse", "-q", "--verify", "refs/remotes/"+rp.upstream()); err == nil {
		rangeSpec = "refs/remotes/" + rp.upstream() + "..HEAD"
	}
	out, err := git(ctx, rp.dir, "rev-list", "--count", rangeSpec)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

func sameDir(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

func message(env *ops.Env) string {
	host, _ := os.Hostname()
	return strings.NewReplacer("{host}", host, "{time}", env.Now().Format("2006-01-02 15:04:05")).Replace(env.Cfg.Sync.Message)
}

type gitError struct {
	sub  string
	code int
	msg  string
}

func (e *gitError) Error() string { return "git " + e.sub + ": " + e.msg }

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		e := &gitError{sub: args[0], code: -1, msg: strings.TrimSpace(stderr.String())}
		var xe *exec.ExitError
		if errors.As(err, &xe) {
			e.code = xe.ExitCode()
		}
		if e.msg == "" {
			e.msg = err.Error()
		}
		return "", e
	}
	return strings.TrimSpace(stdout.String()), nil
}

func ReadState(ctx context.Context, env *ops.Env) (State, error) {
	var s State
	var err error
	if s.Stopped, err = getMeta(ctx, env, keyStopped); err != nil {
		return s, err
	}
	for k, dst := range map[string]*time.Time{keyLastCommit: &s.LastCommit, keyLastPush: &s.LastPush} {
		v, err := getMeta(ctx, env, k)
		if err != nil {
			return s, err
		}
		if v != "" {
			*dst, _ = time.Parse(time.RFC3339, v)
		}
	}
	return s, nil
}

// ReadStatus adds live repository facts to the recorded state. Repository
// problems leave the git fields empty; they surface as a stop on the next Run.
func ReadStatus(ctx context.Context, env *ops.Env) (Status, error) {
	st, err := ReadState(ctx, env)
	if err != nil {
		return Status{}, err
	}
	s := Status{State: st}
	rp, _, err := preflight(ctx, env.Cfg.NotesDir)
	if err != nil {
		return s, nil
	}
	s.Branch, s.Upstream = rp.branch, rp.upstream()
	s.Ahead, _ = aheadOf(ctx, rp)
	if out, err := git(ctx, rp.dir, "status", "--porcelain"); err == nil && out != "" {
		s.Dirty = strings.Count(out, "\n") + 1
	}
	return s, nil
}

func getMeta(ctx context.Context, env *ops.Env, key string) (string, error) {
	var v string
	err := env.Store.DB.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", ops.Errorf(ops.CodeInternal, "read %s: %v", key, err)
	}
	return v, nil
}

func setMeta(ctx context.Context, env *ops.Env, key, val string) error {
	if _, err := env.Store.DB.ExecContext(ctx, "INSERT OR REPLACE INTO meta VALUES(?,?)", key, val); err != nil {
		return ops.Errorf(ops.CodeInternal, "write %s: %v", key, err)
	}
	return nil
}
