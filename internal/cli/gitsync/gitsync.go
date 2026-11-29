package gitsync

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/banorton/gote/internal/cli"
	"github.com/banorton/gote/internal/gitsync"
	opsync "github.com/banorton/gote/internal/ops/gitsync"
)

const usage = "gote sync [--json]\n       gote sync status [--json]"

func init() {
	cli.Register(cli.Command{
		Name:    "sync",
		Summary: "commit and push notes to their git upstream",
		Usage:   usage,
		Run:     run,
	})
	cli.OnConnect(warnStopped)
}

// warnStopped prints one stderr line on every other command while sync is stopped.
func warnStopped(c *cli.Ctx, cmd string) {
	if c.Cfg == nil || !c.Cfg.Sync.Enabled || c.JSON || cmd == "sync" {
		return
	}
	var r opsync.StatusResp
	if err := c.Client.Call(context.Background(), "sync.status", opsync.StatusReq{Brief: true}, &r); err != nil || !r.Stopped {
		return
	}
	fmt.Fprintf(c.Err, "gote: warning: notes sync stopped: %s; fix it and run gote sync\n", r.Error)
}

func run(c *cli.Ctx, args []string) error {
	status := false
	for i, a := range args {
		switch {
		case a == "-h" || a == "--help":
			fmt.Fprintln(c.Out, "usage: "+usage)
			return nil
		case a == "status" && i == 0:
			status = true
		default:
			return cli.Usagef("sync: unexpected argument %q\nusage: %s", a, usage)
		}
	}
	if status {
		return runStatus(c)
	}
	var r gitsync.Result
	if err := c.Client.Call(context.Background(), "sync.run", nil, &r); err != nil {
		return err
	}
	if c.JSON {
		return c.PrintJSON(r)
	}
	switch {
	case r.Skipped != "":
		fmt.Fprintf(c.Out, "skipped: %s\n", r.Skipped)
	case !r.Committed && r.Pushed == 0:
		fmt.Fprintln(c.Out, "nothing to sync")
	}
	if r.Committed {
		fmt.Fprintf(c.Out, "committed %s: %s\n", r.Commit, r.Message)
	}
	if r.Pushed > 0 {
		fmt.Fprintf(c.Out, "pushed %d commit(s) to %s\n", r.Pushed, r.Upstream)
	}
	return nil
}

func runStatus(c *cli.Ctx) error {
	var r opsync.StatusResp
	if err := c.Client.Call(context.Background(), "sync.status", nil, &r); err != nil {
		return err
	}
	if c.JSON {
		return c.PrintJSON(r)
	}
	if !r.Enabled {
		fmt.Fprintln(c.Out, "sync: disabled")
		return nil
	}
	var sb strings.Builder
	if r.Stopped {
		fmt.Fprintf(&sb, "sync: stopped\nerror: %s\n", r.Error)
	} else {
		sb.WriteString("sync: running\n")
	}
	fmt.Fprintf(&sb, "branch: %s\nupstream: %s\nahead: %d\ndirty: %d\nlast commit: %s\nlast push: %s\n",
		orNone(r.Branch), orNone(r.Upstream), r.Ahead, r.Dirty, when(r.LastCommit), when(r.LastPush))
	c.Out.Write([]byte(sb.String()))
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func when(t *time.Time) string {
	if t == nil {
		return "never"
	}
	return t.Local().Format(time.RFC3339)
}
