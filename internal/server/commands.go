package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/banorton/gote/internal/cli"
	"github.com/banorton/gote/internal/client"
	"github.com/banorton/gote/internal/config"
	"github.com/banorton/gote/internal/index"
	"github.com/banorton/gote/internal/ops"
	"github.com/banorton/gote/internal/paths"
	"github.com/banorton/gote/internal/store"
)

func init() {
	cli.Register(cli.Command{
		Name:     "serve",
		Summary:  "run the gote server in the foreground (normally auto-spawned)",
		Usage:    "gote serve",
		NoConfig: true,
		Run:      runServe,
	})
	cli.Register(cli.Command{
		Name:     "server",
		Summary:  "manage the background server: status | stop | start | restart",
		Usage:    "gote server status|stop|start|restart [--force]",
		NoConfig: true,
		Run:      runServerCmd,
	})
}

func runServe(c *cli.Ctx, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	state, err := paths.StateDir()
	if err != nil {
		return err
	}
	sock, err := paths.SocketPath()
	if err != nil {
		return err
	}
	dbPath, err := paths.DBPath()
	if err != nil {
		return err
	}
	s := New(Options{
		Version:    cli.Version,
		ConfigHash: cfg.Fingerprint,
		SocketPath: sock,
		LockPath:   filepath.Join(state, "server.lock"),
		LogPath:    filepath.Join(state, "server.log"),
		Open: func() (*ops.Env, func(), error) {
			st, err := store.Open(dbPath)
			if err != nil {
				return nil, nil, err
			}
			return &ops.Env{Cfg: cfg, Store: st, Index: index.New(st, cfg.NotesDir), Now: time.Now}, func() { st.Close() }, nil
		},
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := s.Run(ctx); err != nil && !errors.Is(err, ErrAlreadyRunning) {
		return err
	}
	return nil
}

// serverHooks are the seams for the server commands; tests replace them.
type serverHooks struct {
	Socket   func() (string, error)
	Probe    func(socket string) (client.ServerInfo, error)
	Shutdown func(socket string) error
	WaitGone func(socket string, d time.Duration) error
	// Start spawns exe as the server and waits until it reports version and config.
	Start func(exe, socket, version, config string) error
	// Exe is the real path of the running binary.
	Exe func() (string, error)
	// Enabled reports whether server mode is on, and the config fingerprint.
	Enabled func(c *cli.Ctx) (enabled bool, fingerprint string, err error)
}

var srvHooks = serverHooks{
	Socket:   paths.SocketPath,
	Probe:    client.Probe,
	Shutdown: client.Shutdown,
	WaitGone: client.WaitGone,
	Start: func(exe, socket, version, config string) error {
		state, err := paths.StateDir()
		if err != nil {
			return err
		}
		return client.StartBinary(exe, socket, filepath.Join(state, "server.log"), version, config)
	},
	Exe: func() (string, error) {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(exe)
	},
	Enabled: func(c *cli.Ctx) (bool, string, error) {
		cfg, err := config.Load()
		if err != nil {
			return false, "", err
		}
		return cfg.Server && !c.NoServer, cfg.Fingerprint, nil
	},
}

func runServerCmd(c *cli.Ctx, args []string) error {
	const usage = "usage: gote server status|stop|start|restart [--force]"
	if len(args) == 0 {
		return cli.Usagef(usage)
	}
	switch args[0] {
	case "start", "restart":
		fs := c.FlagSet("server " + args[0])
		force := fs.Bool("force", false, "restart even if an editor or note tab is open")
		if err := fs.Parse(args[1:]); err != nil {
			return cli.Usagef("%v", err)
		}
		if fs.NArg() > 0 || (*force && args[0] != "restart") {
			return cli.Usagef(usage)
		}
		return runStartRestart(c, args[0] == "restart", *force)
	case "status", "stop":
		if len(args) != 1 {
			return cli.Usagef(usage)
		}
	default:
		return cli.Usagef(usage)
	}
	sock, err := paths.SocketPath()
	if err != nil {
		return err
	}
	info, probeErr := client.Probe(sock)
	if args[0] == "status" {
		if c.JSON {
			if probeErr != nil {
				return c.PrintJSON(map[string]any{"running": false, "socket": sock})
			}
			return c.PrintJSON(map[string]any{"running": true, "version": info.Version, "pid": info.PID, "started": info.Started, "web_clients": info.WebClients, "socket": sock})
		}
		if probeErr != nil {
			fmt.Fprintln(c.Out, "server not running")
			return nil
		}
		fmt.Fprintf(c.Out, "server running: version %s, pid %d, started %s, web clients %d\nsocket: %s\n", info.Version, info.PID, info.Started, info.WebClients, sock)
		return nil
	}
	if probeErr != nil {
		if c.JSON {
			return c.PrintJSON(map[string]any{"stopped": false, "running": false})
		}
		fmt.Fprintln(c.Out, "server not running")
		return nil
	}
	if err := client.Shutdown(sock); err != nil {
		return fmt.Errorf("stop server: %w", err)
	}
	if err := client.WaitGone(sock, 3*time.Second); err != nil {
		return err
	}
	if c.JSON {
		return c.PrintJSON(map[string]any{"stopped": true})
	}
	fmt.Fprintln(c.Out, "server stopped")
	return nil
}

func runStartRestart(c *cli.Ctx, restart, force bool) error {
	enabled, fp, err := srvHooks.Enabled(c)
	if err != nil {
		return err
	}
	if !enabled {
		return cli.Usagef("server mode is off (server: false in config, or --no-server); nothing to %s", map[bool]string{false: "start", true: "restart"}[restart])
	}
	sock, err := srvHooks.Socket()
	if err != nil {
		return err
	}
	old, probeErr := srvHooks.Probe(sock)
	running := probeErr == nil
	if running && !restart {
		if c.JSON {
			return c.PrintJSON(map[string]any{"state": "running", "started": false, "version": old.Version, "pid": old.PID})
		}
		fmt.Fprintf(c.Out, "server already running %s (pid %d)\n", old.Version, old.PID)
		return nil
	}
	if running {
		if old.WebClients > 0 && !force {
			return fmt.Errorf("an editor or note tab is open (%d); close it or pass --force", old.WebClients)
		}
		if err := srvHooks.Shutdown(sock); err != nil {
			return fmt.Errorf("stop server %s: %w", old.Version, err)
		}
		if err := srvHooks.WaitGone(sock, 3*time.Second); err != nil {
			return err
		}
	}
	exe, err := srvHooks.Exe()
	if err != nil {
		return err
	}
	if err := srvHooks.Start(exe, sock, cli.Version, fp); err != nil {
		return fmt.Errorf("start server: %w", err)
	}
	info, err := srvHooks.Probe(sock)
	if err != nil {
		return fmt.Errorf("start server: %w", err)
	}
	if c.JSON {
		m := map[string]any{"state": "running", "started": true, "version": info.Version, "pid": info.PID}
		if running {
			m["state"], m["previous"] = "restarted", old.Version
		}
		return c.PrintJSON(m)
	}
	if running {
		fmt.Fprintf(c.Out, "restarted gote server %s → %s (pid %d)\n", old.Version, info.Version, info.PID)
	} else {
		fmt.Fprintf(c.Out, "started gote server %s (pid %d)\n", info.Version, info.PID)
	}
	return nil
}
