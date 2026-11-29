package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/banorton/gote/internal/cli"
	"github.com/banorton/gote/internal/client"
)

type fakeSrv struct {
	running    bool
	info       client.ServerInfo
	serverless bool
	startErr   error
	calls      []string
}

func (f *fakeSrv) install(t *testing.T) {
	old, oldVer := srvHooks, cli.Version
	cli.Version = "v2.0.0"
	srvHooks = serverHooks{
		Socket: func() (string, error) { return "sock", nil },
		Probe: func(string) (client.ServerInfo, error) {
			if !f.running {
				return client.ServerInfo{}, fmt.Errorf("no server")
			}
			return f.info, nil
		},
		Shutdown: func(string) error { f.calls = append(f.calls, "shutdown"); f.running = false; return nil },
		WaitGone: func(string, time.Duration) error { f.calls = append(f.calls, "waitgone"); return nil },
		Start: func(exe, sock, version, cfg string) error {
			f.calls = append(f.calls, "start "+version+" "+cfg)
			if f.startErr != nil {
				return f.startErr
			}
			f.running = true
			f.info = client.ServerInfo{Version: version, PID: 77}
			return nil
		},
		Exe: func() (string, error) { return "/bin/gote", nil },
		Enabled: func(c *cli.Ctx) (bool, string, error) {
			return !f.serverless && !c.NoServer, "fp", nil
		},
	}
	t.Cleanup(func() { srvHooks, cli.Version = old, oldVer })
}

func runSrv(args ...string) (out string, err error) {
	var o, e bytes.Buffer
	c := &cli.Ctx{Out: &o, Err: &e}
	rest := []string{}
	for _, a := range args {
		if a == "--json" {
			c.JSON = true
			continue
		}
		rest = append(rest, a)
	}
	err = runServerCmd(c, rest)
	return o.String(), err
}

func isUsage(err error) bool { var ue *cli.UsageError; return errors.As(err, &ue) }

func TestStartWhenRunning(t *testing.T) {
	f := &fakeSrv{running: true, info: client.ServerInfo{Version: "v1.9.0", PID: 5}}
	f.install(t)
	out, err := runSrv("start")
	if err != nil || len(f.calls) != 0 || out != "server already running v1.9.0 (pid 5)\n" {
		t.Fatalf("out=%q err=%v calls=%v", out, err, f.calls)
	}
}

func TestStartWhenRunningJSON(t *testing.T) {
	f := &fakeSrv{running: true, info: client.ServerInfo{Version: "v1.9.0", PID: 5}}
	f.install(t)
	out, err := runSrv("start", "--json")
	var m map[string]any
	if err != nil || json.Unmarshal([]byte(out), &m) != nil {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if m["state"] != "running" || m["started"] != false || m["version"] != "v1.9.0" || m["pid"] != float64(5) {
		t.Fatalf("m=%v", m)
	}
}

func TestStartWhenStopped(t *testing.T) {
	f := &fakeSrv{}
	f.install(t)
	out, err := runSrv("start")
	if err != nil || strings.Join(f.calls, ",") != "start v2.0.0 fp" || out != "started gote server v2.0.0 (pid 77)\n" {
		t.Fatalf("out=%q err=%v calls=%v", out, err, f.calls)
	}
}

func TestStartWhenStoppedJSON(t *testing.T) {
	f := &fakeSrv{}
	f.install(t)
	out, _ := runSrv("start", "--json")
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil || m["state"] != "running" || m["started"] != true || m["pid"] != float64(77) {
		t.Fatalf("out=%q", out)
	}
}

func TestStartFailure(t *testing.T) {
	f := &fakeSrv{startErr: errors.New("boom")}
	f.install(t)
	if _, err := runSrv("start"); err == nil || isUsage(err) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err=%v", err)
	}
}

func TestServerlessErrors(t *testing.T) {
	for _, sub := range []string{"start", "restart"} {
		f := &fakeSrv{serverless: true}
		f.install(t)
		_, err := runSrv(sub)
		if !isUsage(err) || !strings.Contains(err.Error(), "server mode is off") || len(f.calls) != 0 {
			t.Fatalf("%s: err=%v calls=%v", sub, err, f.calls)
		}
	}
}

func TestRestartIdle(t *testing.T) {
	f := &fakeSrv{running: true, info: client.ServerInfo{Version: "v1.9.0", PID: 5}}
	f.install(t)
	out, err := runSrv("restart")
	if err != nil || strings.Join(f.calls, ",") != "shutdown,waitgone,start v2.0.0 fp" {
		t.Fatalf("err=%v calls=%v", err, f.calls)
	}
	if out != "restarted gote server v1.9.0 → v2.0.0 (pid 77)\n" {
		t.Fatalf("out=%q", out)
	}
}

func TestRestartJSON(t *testing.T) {
	f := &fakeSrv{running: true, info: client.ServerInfo{Version: "v1.9.0", PID: 5}}
	f.install(t)
	out, err := runSrv("restart", "--json")
	var m map[string]any
	if err != nil || json.Unmarshal([]byte(out), &m) != nil {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if m["state"] != "restarted" || m["previous"] != "v1.9.0" || m["version"] != "v2.0.0" || m["pid"] != float64(77) {
		t.Fatalf("m=%v", m)
	}
}

func TestRestartRefusedWithWebClient(t *testing.T) {
	f := &fakeSrv{running: true, info: client.ServerInfo{Version: "v1.9.0", PID: 5, WebClients: 2}}
	f.install(t)
	_, err := runSrv("restart")
	if err == nil || isUsage(err) || err.Error() != "an editor or note tab is open (2); close it or pass --force" || len(f.calls) != 0 {
		t.Fatalf("err=%v calls=%v", err, f.calls)
	}
}

func TestRestartForceWithWebClient(t *testing.T) {
	f := &fakeSrv{running: true, info: client.ServerInfo{Version: "v1.9.0", PID: 5, WebClients: 2}}
	f.install(t)
	if _, err := runSrv("restart", "--force"); err != nil || strings.Join(f.calls, ",") != "shutdown,waitgone,start v2.0.0 fp" {
		t.Fatalf("err=%v calls=%v", err, f.calls)
	}
}

func TestRestartWhenNotRunningStarts(t *testing.T) {
	f := &fakeSrv{}
	f.install(t)
	out, err := runSrv("restart")
	if err != nil || strings.Join(f.calls, ",") != "start v2.0.0 fp" || out != "started gote server v2.0.0 (pid 77)\n" {
		t.Fatalf("out=%q err=%v calls=%v", out, err, f.calls)
	}
}

func TestStartRestartBadArgs(t *testing.T) {
	f := &fakeSrv{}
	f.install(t)
	for _, a := range [][]string{{"start", "--force"}, {"restart", "x"}, {"start", "x"}} {
		if _, err := runSrv(a...); !isUsage(err) {
			t.Errorf("%v: err=%v", a, err)
		}
	}
}
