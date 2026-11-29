package e2e

import (
	"strings"
	"testing"
)

func TestServerStartRestartStop(t *testing.T) {
	e := newEnv(t)
	if s := e.serverStatus(); s.Running {
		t.Fatalf("running before start: %+v", s)
	}
	if out := e.ok("server", "start"); !strings.HasPrefix(out, "started gote server vA (pid ") {
		t.Fatalf("start: %q", out)
	}
	first := e.serverStatus()
	if !first.Running || first.PID == 0 {
		t.Fatalf("status after start: %+v", first)
	}
	if out := e.ok("server", "start"); !strings.HasPrefix(out, "server already running vA (pid ") {
		t.Fatalf("second start: %q", out)
	}
	if out := e.ok("server", "restart"); !strings.HasPrefix(out, "restarted gote server vA → vA (pid ") {
		t.Fatalf("restart: %q", out)
	}
	second := e.serverStatus()
	if !second.Running || second.PID == first.PID {
		t.Fatalf("pid not replaced: %+v -> %+v", first, second)
	}
	waitDead(t, first.PID)
	e.ok("server", "stop")
	if e.serverStatus().Running {
		t.Fatal("still running after stop")
	}
}

func TestServerStartServerless(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("server: false\n")
	for _, sub := range []string{"start", "restart"} {
		r := e.run("server", sub)
		if r.code != 2 || !strings.Contains(r.err, "server mode is off") {
			t.Fatalf("%s: %+v", sub, r)
		}
	}
	if e.serverStatus().Running {
		t.Fatal("server started")
	}
}
