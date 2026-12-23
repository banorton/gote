package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (e *env) git(dir string, args ...string) string {
	e.t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Env = append(os.Environ(), e.extra...)
	out, err := c.CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitNotes makes notes_dir a clone of a bare remote with one pushed commit,
// using a throwaway git identity, and returns the remote path.
func gitNotes(e *env) string {
	e.t.Helper()
	gc := filepath.Join(e.root, "gitconfig")
	os.WriteFile(gc, []byte("[user]\n\tname = T\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n"), 0o644)
	e.extra = append(e.extra, "GIT_CONFIG_GLOBAL="+gc, "GIT_CONFIG_NOSYSTEM=1")
	remote := filepath.Join(e.root, "r.git")
	e.git(e.root, "init", "-q", "--bare", remote)
	os.RemoveAll(e.dir)
	e.git(e.root, "clone", "-q", remote, e.dir)
	e.write("a.md", "# a\n")
	e.git(e.dir, "add", "-A")
	e.git(e.dir, "commit", "-q", "-m", "init")
	e.git(e.dir, "push", "-q", "-u", "origin", "main")
	return remote
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(budget(15 * time.Second))
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSyncDisabled(t *testing.T) {
	e := newEnv(t)
	r := e.run("--no-server", "sync")
	if r.code != 1 || !strings.Contains(r.err, "sync is not enabled (set sync.enabled in") {
		t.Fatalf("%+v", r)
	}
	if out := e.ok("--no-server", "sync", "status"); out != "sync: disabled\n" {
		t.Fatalf("%q", out)
	}
}

func TestSyncServerPushesAndStops(t *testing.T) {
	e := newEnv(t)
	remote := gitNotes(e)
	e.writeConfig("sync:\n  enabled: true\n  commit_after: 1s\n")
	remoteLog := func() string { return e.git(remote, "log", "--format=%s", "main") }

	e.write("b.md", "# b\n")
	e.ok("ls")
	waitUntil(t, "server push", func() bool { return strings.HasPrefix(remoteLog(), "gote: sync ") })
	// The remote has the commit slightly before git updates the local tracking ref.
	var out string
	waitUntil(t, "push to be recorded", func() bool {
		out = e.ok("sync", "status")
		return strings.Contains(out, "ahead: 0")
	})

	for _, w := range []string{"sync: running", "branch: main", "upstream: origin/main", "ahead: 0", "dirty: 0"} {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q in %q", w, out)
		}
	}

	other := filepath.Join(e.root, "o")
	e.git(e.root, "clone", "-q", remote, other)
	os.WriteFile(filepath.Join(other, "c.md"), []byte("# c\n"), 0o644)
	e.git(other, "add", "-A")
	e.git(other, "commit", "-q", "-m", "elsewhere")
	e.git(other, "push", "-q")

	e.write("d.md", "# d\n")
	e.ok("ls")
	waitUntil(t, "sync to stop", func() bool {
		var s struct{ Stopped bool }
		json.Unmarshal([]byte(e.ok("--json", "sync", "status")), &s)
		return s.Stopped
	})
	if remoteLog() == "" || !strings.HasPrefix(remoteLog(), "elsewhere") {
		t.Fatalf("remote overwritten: %q", remoteLog())
	}

	r := e.run("ls")
	if r.code != 0 || !strings.Contains(r.err, "gote: warning: notes sync stopped: git push:") || !strings.Contains(r.err, "run gote sync") {
		t.Fatalf("no warning: %+v", r)
	}
	if r := e.run("--json", "ls"); strings.Contains(r.err, "warning") {
		t.Fatalf("warning in --json: %q", r.err)
	}
	if r := e.run("sync"); r.code != 1 || !strings.Contains(r.err, "sync stopped: git push:") {
		t.Fatalf("%+v", r)
	}

	e.git(e.dir, "pull", "-q", "--no-rebase", "--no-edit")
	out = e.ok("sync")
	if !strings.Contains(out, "pushed ") || !strings.Contains(out, "to origin/main") {
		t.Fatalf("%q", out)
	}
	if r := e.run("ls"); strings.Contains(r.err, "warning") {
		t.Fatalf("warning after recovery: %q", r.err)
	}
}

func TestSyncInProcess(t *testing.T) {
	e := newEnv(t)
	remote := gitNotes(e)
	e.writeConfig("server: false\nsync:\n  enabled: true\n  message: backup {host}\n")
	e.write("b.md", "# b\n")
	out := e.ok("sync")
	if !strings.HasPrefix(out, "committed ") || !strings.Contains(out, ": backup ") || !strings.Contains(out, "pushed 1 commit(s) to origin/main") {
		t.Fatalf("%q", out)
	}
	if got := e.git(remote, "log", "-1", "--format=%s", "main"); !strings.HasPrefix(got, "backup ") {
		t.Fatalf("%q", got)
	}
	if out := e.ok("sync"); out != "nothing to sync\n" {
		t.Fatalf("%q", out)
	}
	var r map[string]any
	if err := json.Unmarshal([]byte(e.ok("--json", "sync")), &r); err != nil || r["committed"] != false || r["pushed"] != float64(0) {
		t.Fatalf("%v %v", err, r)
	}
}
