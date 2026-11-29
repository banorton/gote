package gitsync

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/banorton/gote/internal/config"
	"github.com/banorton/gote/internal/index"
	"github.com/banorton/gote/internal/ops"
	"github.com/banorton/gote/internal/store"
)

// isolateGit keeps the user's git config and identity out of tests.
func isolateGit(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.WriteFile(filepath.Join(home, "gitconfig"), []byte("[user]\n\tname = T\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n"), 0o644)
}

func tgit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

type fixture struct {
	env    *ops.Env
	notes  string
	remote string
}

// newFixture makes a bare remote and a clone of it as notes_dir, with one
// pushed commit so main tracks origin/main.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	isolateGit(t)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	notes := filepath.Join(root, "notes")
	tgit(t, root, "init", "-q", "--bare", remote)
	tgit(t, root, "clone", "-q", remote, notes)
	os.WriteFile(filepath.Join(notes, "a.md"), []byte("a\n"), 0o644)
	tgit(t, notes, "add", "-A")
	tgit(t, notes, "commit", "-q", "-m", "init")
	tgit(t, notes, "push", "-q", "-u", "origin", "main")
	return newFixtureAt(t, notes, remote)
}

func newFixtureAt(t *testing.T, notes, remote string) *fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "gote.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := &config.Config{NotesDir: notes, Sync: config.Sync{Enabled: true, CommitAfter: 50 * time.Millisecond, Message: "sync {host} {time}"}}
	now := func() time.Time { return time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local) }
	return &fixture{env: &ops.Env{Cfg: cfg, Store: st, Index: index.New(st, notes), Now: now}, notes: notes, remote: remote}
}

func (f *fixture) write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.notes, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) remoteLog(t *testing.T) string {
	return tgit(t, f.remote, "log", "--format=%s", "main")
}

func (f *fixture) state(t *testing.T) State {
	t.Helper()
	s, err := ReadState(context.Background(), f.env)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCommitAndPush(t *testing.T) {
	f := newFixture(t)
	f.write(t, "b.md", "b\n")
	r, err := Run(context.Background(), f.env, false)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	want := "sync " + host + " 2026-11-29 10:00:00"
	if !r.Committed || r.Message != want || r.Pushed != 1 || r.Upstream != "origin/main" || len(r.Commit) < 7 {
		t.Fatalf("%+v", r)
	}
	if got := f.remoteLog(t); got != want+"\ninit" {
		t.Fatalf("remote log %q", got)
	}
	if s := f.state(t); s.Stopped != "" || s.LastCommit.IsZero() || s.LastPush.IsZero() {
		t.Fatalf("%+v", s)
	}
}

func TestNothingToSync(t *testing.T) {
	f := newFixture(t)
	r, err := Run(context.Background(), f.env, false)
	if err != nil || r.Committed || r.Pushed != 0 || r.Skipped != "" {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestPushesExistingCommits(t *testing.T) {
	f := newFixture(t)
	f.write(t, "b.md", "b\n")
	tgit(t, f.notes, "add", "b.md")
	tgit(t, f.notes, "commit", "-q", "-m", "manual")
	r, err := Run(context.Background(), f.env, false)
	if err != nil || r.Committed || r.Pushed != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	if got := f.remoteLog(t); got != "manual\ninit" {
		t.Fatalf("%q", got)
	}
}

func TestFirstPushWithoutRemoteTrackingRef(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	notes := filepath.Join(root, "notes")
	tgit(t, root, "init", "-q", "--bare", remote)
	tgit(t, root, "init", "-q", notes)
	tgit(t, notes, "remote", "add", "origin", remote)
	tgit(t, notes, "config", "branch.main.remote", "origin")
	tgit(t, notes, "config", "branch.main.merge", "refs/heads/main")
	f := newFixtureAt(t, notes, remote)
	f.write(t, "a.md", "a\n")
	r, err := Run(context.Background(), f.env, false)
	if err != nil || !r.Committed || r.Pushed != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	if got := f.remoteLog(t); !strings.HasPrefix(got, "sync ") {
		t.Fatalf("%q", got)
	}
}

func TestRejectedPushStops(t *testing.T) {
	f := newFixture(t)
	other := filepath.Join(t.TempDir(), "other")
	tgit(t, filepath.Dir(other), "clone", "-q", f.remote, other)
	os.WriteFile(filepath.Join(other, "c.md"), []byte("c\n"), 0o644)
	tgit(t, other, "add", "-A")
	tgit(t, other, "commit", "-q", "-m", "elsewhere")
	tgit(t, other, "push", "-q")

	f.write(t, "b.md", "b\n")
	_, err := Run(context.Background(), f.env, false)
	if err == nil || !strings.Contains(err.Error(), "push") {
		t.Fatalf("want push error, got %v", err)
	}
	s := f.state(t)
	if !strings.Contains(s.Stopped, "push") {
		t.Fatalf("not stopped: %+v", s)
	}
	if got := f.remoteLog(t); got != "elsewhere\ninit" {
		t.Fatalf("remote changed: %q", got)
	}

	f.write(t, "d.md", "d\n")
	r, err := Run(context.Background(), f.env, false)
	if err != nil || r.Skipped != SkipStopped || r.Committed {
		t.Fatalf("stopped sync ran: %v %+v", err, r)
	}

	tgit(t, f.notes, "add", "-A")
	tgit(t, f.notes, "commit", "-q", "-m", "local")
	tgit(t, f.notes, "pull", "-q", "--no-rebase", "--no-edit")
	r, err = Run(context.Background(), f.env, true)
	if err != nil || r.Pushed == 0 {
		t.Fatalf("forced run: %v %+v", err, r)
	}
	if s := f.state(t); s.Stopped != "" {
		t.Fatalf("still stopped: %+v", s)
	}
}

func TestMergeInProgressSkips(t *testing.T) {
	f := newFixture(t)
	os.WriteFile(filepath.Join(f.notes, ".git", "MERGE_HEAD"), []byte(tgit(t, f.notes, "rev-parse", "HEAD")+"\n"), 0o644)
	f.write(t, "b.md", "b\n")
	r, err := Run(context.Background(), f.env, false)
	if err != nil || r.Skipped != SkipBusy || r.Committed {
		t.Fatalf("%v %+v", err, r)
	}
	if s := f.state(t); s.Stopped != "" {
		t.Fatalf("busy repo stopped sync: %+v", s)
	}
}

func TestPreflightStops(t *testing.T) {
	cases := map[string]struct {
		prep func(t *testing.T, f *fixture)
		want string
	}{
		"detached": {func(t *testing.T, f *fixture) {
			tgit(t, f.notes, "checkout", "-q", "--detach")
		}, "detached HEAD"},
		"noupstream": {func(t *testing.T, f *fixture) {
			tgit(t, f.notes, "checkout", "-q", "-b", "side")
		}, "branch side has no upstream"},
		"subdir": {func(t *testing.T, f *fixture) {
			sub := filepath.Join(f.notes, "sub")
			os.Mkdir(sub, 0o755)
			f.env.Cfg.NotesDir = sub
		}, "not the top of a git work tree"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			tc.prep(t, f)
			_, err := Run(context.Background(), f.env, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			if s := f.state(t); !strings.Contains(s.Stopped, tc.want) {
				t.Fatalf("%+v", s)
			}
		})
	}
}

func TestNotARepoStops(t *testing.T) {
	isolateGit(t)
	f := newFixtureAt(t, t.TempDir(), "")
	if _, err := Run(context.Background(), f.env, false); err == nil || !strings.Contains(err.Error(), "not the top of a git work tree") {
		t.Fatalf("%v", err)
	}
}

func TestStatus(t *testing.T) {
	f := newFixture(t)
	f.write(t, "b.md", "b\n")
	f.write(t, "c.md", "c\n")
	s, err := ReadStatus(context.Background(), f.env)
	if err != nil {
		t.Fatal(err)
	}
	if s.Branch != "main" || s.Upstream != "origin/main" || s.Ahead != 0 || s.Dirty != 2 || s.Stopped != "" {
		t.Fatalf("%+v", s)
	}
}

func TestUnreachableRemoteStops(t *testing.T) {
	f := newFixture(t)
	tgit(t, f.notes, "remote", "set-url", "origin", "https://127.0.0.1:1/none.git")
	f.write(t, "b.md", "b\n")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := Run(ctx, f.env, false); err == nil || ctx.Err() != nil {
		t.Fatalf("want quick push failure, got %v (ctx %v)", err, ctx.Err())
	}
}

func TestBackgroundCommitsAfterQuiet(t *testing.T) {
	f := newFixture(t)
	f.write(t, "b.md", "b\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := StartBackground(ctx, f.env, t.Logf)
	defer stop()
	waitFor(t, func() bool { return strings.Count(f.remoteLog(t), "\n") == 1 })

	f.write(t, "c.md", "c\n")
	if _, err := f.env.Index.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Count(f.remoteLog(t), "\n") == 2 })
}

func TestBackgroundDisabled(t *testing.T) {
	f := newFixture(t)
	f.env.Cfg.Sync.Enabled = false
	f.write(t, "b.md", "b\n")
	stop := StartBackground(context.Background(), f.env, t.Logf)
	time.Sleep(200 * time.Millisecond)
	stop()
	if got := f.remoteLog(t); got != "init" {
		t.Fatalf("%q", got)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
