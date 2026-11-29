package notes

import (
	"errors"
	"fmt"
	"strings"

	"github.com/banorton/gote/internal/cli"
	"github.com/banorton/gote/internal/cli/results"
	opsnotes "github.com/banorton/gote/internal/ops/notes"
	"github.com/banorton/gote/internal/tui/menu"
)

var runMenu = menu.Run

var allActions = []menu.Action{"open", "delete", "pin", "view", "rename", "unpin", "yank"}

type hit struct {
	opsnotes.Ref
	Snippet string `json:"snippet,omitempty"`
	// item overrides the default menu entry (set by ShowResults).
	item *menu.Item
}

type lister struct {
	name string
	list func(c *cli.Ctx, args []string) ([]hit, error)
}

func toHits(rs []opsnotes.Ref) []hit {
	out := make([]hit, len(rs))
	for i, r := range rs {
		out[i] = hit{Ref: r}
	}
	return out
}

func listRecent(c *cli.Ctx, args []string) ([]hit, error) {
	fs := c.FlagSet("recent")
	n := fs.Int("n", 0, "max notes")
	all := fs.Bool("all", false, "include archived notes")
	pos, err := parseInterleaved(fs, args)
	if err != nil {
		return nil, err
	}
	if len(pos) > 0 {
		return nil, cli.Usagef("usage: gote recent [-n N] [--all]")
	}
	var rs []opsnotes.Ref
	if err := call(c, "notes.recent", opsnotes.RecentReq{Limit: *n, All: *all}, &rs); err != nil {
		return nil, err
	}
	return toHits(rs), nil
}

// noArgsAll parses a lister that takes only --all.
func noArgsAll(c *cli.Ctx, name string, args []string) (bool, error) {
	fs := c.FlagSet(name)
	all := fs.Bool("all", false, "include archived notes")
	pos, err := parseInterleaved(fs, args)
	if err != nil {
		return false, err
	}
	if len(pos) > 0 {
		return false, cli.Usagef("usage: gote %s [--all]", name)
	}
	return *all, nil
}

func listPinned(c *cli.Ctx, args []string) ([]hit, error) {
	all, err := noArgsAll(c, "pinned", args)
	if err != nil {
		return nil, err
	}
	var rs []opsnotes.Ref
	if err := call(c, "pins.list", opsnotes.PinsListReq{All: all}, &rs); err != nil {
		return nil, err
	}
	return toHits(rs), nil
}

func listAll(c *cli.Ctx, args []string) ([]hit, error) {
	all, err := noArgsAll(c, "get", args)
	if err != nil {
		return nil, err
	}
	var rs []opsnotes.Ref
	if err := call(c, "notes.list", opsnotes.ListReq{All: all}, &rs); err != nil {
		return nil, err
	}
	return toHits(rs), nil
}

func listTagged(c *cli.Ctx, args []string) ([]hit, error) {
	fs := c.FlagSet("tag")
	all := fs.Bool("all", false, "include archived notes")
	tags, err := parseInterleaved(fs, args)
	if err != nil {
		return nil, err
	}
	if len(tags) == 0 {
		return nil, cli.Usagef("usage: gote tag [--all] <tag> [tag...]")
	}
	var rs []opsnotes.Ref
	if err := call(c, "tags.notes", opsnotes.TagsNotesReq{Tags: tags, All: *all}, &rs); err != nil {
		return nil, err
	}
	return toHits(rs), nil
}

type fuzzyResp struct {
	Results []opsnotes.Ref `json:"results"`
}

// searchQuery is full-text (filters allowed); tag add --query uses it.
func searchQuery(c *cli.Ctx, q string) ([]hit, error) {
	var r struct {
		Results []struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Kind    string `json:"kind"`
			Path    string `json:"path"`
			Snippet string `json:"snippet"`
		} `json:"results"`
	}
	if err := call(c, "search.query", map[string]any{"q": q, "limit": 0, "semantic": false}, &r); err != nil {
		return nil, err
	}
	out := make([]hit, len(r.Results))
	for i, x := range r.Results {
		out[i] = hit{Ref: opsnotes.Ref{ID: x.ID, Title: x.Title, Kind: x.Kind, Path: x.Path}, Snippet: x.Snippet}
	}
	return out, nil
}

// listSearch is fuzzy over titles, paths and aliases, like `gote search <words>`.
func listSearch(c *cli.Ctx, args []string) ([]hit, error) {
	fs := c.FlagSet("search")
	n := fs.Int("n", 0, "max notes")
	all := fs.Bool("all", false, "include archived notes")
	pos, err := parseInterleaved(fs, args)
	if err != nil {
		return nil, err
	}
	q := joined(pos)
	if q == "" {
		return nil, cli.Usagef("usage: gote search <words>")
	}
	var r fuzzyResp
	if err := call(c, "search.fuzzy", map[string]any{"q": q, "limit": *n, "all": *all}, &r); err != nil {
		return nil, err
	}
	return toHits(r.Results), nil
}

var listers = map[string]lister{
	"r": {"recent", listRecent},
	"s": {"search", listSearch},
	"t": {"tag", listTagged},
	"p": {"pinned", listPinned},
}

func confirm(c *cli.Ctx, msg string) (bool, error) {
	a, err := prompt(c, msg+" [y/N]", "")
	if err != nil {
		return false, err
	}
	return strings.EqualFold(a, "y") || strings.EqualFold(a, "yes"), nil
}

func perform(c *cli.Ctx, h hit, action menu.Action) error {
	switch action {
	case "open":
		return editNote(c, h.ID, h.Path)
	case "delete":
		ok, err := confirm(c, fmt.Sprintf("Delete %q?", h.Title))
		if err != nil || !ok {
			return err
		}
		return deleteID(c, h.ID)
	case "pin":
		return pinID(c, h.ID, true)
	case "unpin":
		return pinID(c, h.ID, false)
	case "view":
		return cli.Invoke(c, "view", []string{h.ID})
	case "yank":
		return yankRef(c, h.Ref, false)
	case "rename":
		n, err := prompt(c, "New name", h.Title)
		if err != nil || n == "" || n == h.Title {
			return err
		}
		return renameID(c, h.ID, n)
	}
	return fmt.Errorf("unknown action %q", action)
}

// pick lists hits and, on a terminal, runs the menu and the chosen action.
// Without a terminal (or with --json) it prints the list instead.
func pick(c *cli.Ctx, hits []hit, action menu.Action) error {
	if c.JSON {
		if hits == nil {
			hits = []hit{}
		}
		return c.PrintJSON(hits)
	}
	if len(hits) == 0 {
		fmt.Fprintln(c.Out, "no notes")
		return nil
	}
	items := make([]menu.Item, len(hits))
	for i, h := range hits {
		items[i] = menu.Item{ID: h.ID, Title: h.Title, Detail: h.Snippet}
		if h.item != nil {
			items[i] = *h.item
		}
	}
	it, act, err := runMenu(items, action, allActions)
	switch {
	case errors.Is(err, menu.ErrCancelled):
		return nil
	case errors.Is(err, menu.ErrNotTTY):
		for _, h := range hits {
			fmt.Fprintf(c.Out, "%s\t%s\n", h.ID, h.Title)
		}
		return nil
	case err != nil:
		return err
	}
	for _, h := range hits {
		if h.ID == it.ID {
			return perform(c, h, act)
		}
	}
	return fmt.Errorf("menu returned unknown item %q", it.ID)
}

// ShowResults puts search results in the home-row menu (open preselected),
// each entry rendered by st: bold title, dim location, snippet beneath.
func ShowResults(c *cli.Ctx, rows []results.Row, st results.Style) error {
	hits := make([]hit, len(rows))
	for i, r := range rows {
		it := results.MenuItem(r, st)
		hits[i] = hit{Ref: opsnotes.Ref{ID: r.ID, Title: r.Title}, item: &it}
	}
	if err := resolveRefs(c, hits); err != nil {
		return err
	}
	return pick(c, hits, "open")
}

// resolveRefs fills Kind and Path, which actions need, from the note ids.
func resolveRefs(c *cli.Ctx, hits []hit) error {
	for i := range hits {
		r, err := resolve(c, hits[i].ID)
		if err != nil {
			return err
		}
		hits[i].Ref = r
	}
	return nil
}

func listAndPick(c *cli.Ctx, l func(*cli.Ctx, []string) ([]hit, error), args []string, action menu.Action) error {
	hits, err := l(c, args)
	if err != nil {
		return err
	}
	return pick(c, hits, action)
}

var actionKeys = map[string]menu.Action{
	"o": "open", "d": "delete", "p": "pin", "v": "view", "r": "rename", "u": "unpin", "y": "yank",
}

func init() {
	cli.Register(cli.Command{Name: "recent", Aliases: []string{"r"}, Summary: "menu of recently opened notes",
		Usage: "gote recent [-n N] [--all]",
		Run:   func(c *cli.Ctx, args []string) error { return listAndPick(c, listRecent, args, "open") }})
	cli.Register(cli.Command{Name: "get", Aliases: []string{"g"}, Summary: "menu of all notes",
		Usage: "gote get [--all]",
		Run:   func(c *cli.Ctx, args []string) error { return listAndPick(c, listAll, args, "open") }})

	combos := []string{"ro", "rd", "rp", "rv", "rr", "so", "sd", "sp", "sv", "sr", "to", "td", "tp", "tv", "tr", "po", "pd", "pv", "pu", "pr", "ry", "sy", "ty", "py"}
	for _, name := range combos {
		l, act := listers[name[:1]], actionKeys[name[1:]]
		cli.Register(cli.Command{Name: name, Summary: fmt.Sprintf("%s menu, %s selected note", l.name, act),
			Usage: fmt.Sprintf("gote %s [args]", name),
			Run:   func(c *cli.Ctx, args []string) error { return listAndPick(c, l.list, args, act) }})
	}
}
