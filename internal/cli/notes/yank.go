package notes

import (
	"bytes"
	"fmt"

	"github.com/banorton/gote/internal/cli"
	clicrypt "github.com/banorton/gote/internal/cli/crypt"
	"github.com/banorton/gote/internal/clipboard"
	"github.com/banorton/gote/internal/crypt"
	opsnotes "github.com/banorton/gote/internal/ops/notes"
	"github.com/banorton/gote/internal/parse/frontmatter"
)

var copyText = clipboard.Copy

// yankText is the note body without frontmatter and one leading blank line;
// raw keeps the whole file.
func yankText(text string, raw bool) string {
	if raw {
		return text
	}
	_, body, _, _ := frontmatter.Split([]byte(text))
	for _, nl := range []string{"\r\n", "\n"} {
		if b, ok := bytes.CutPrefix(body, []byte(nl)); ok {
			body = b
			break
		}
	}
	return string(body)
}

// yankRef copies a note's text, or a drawing's path, to the clipboard.
func yankRef(c *cli.Ctx, r opsnotes.Ref, raw bool) error {
	var text, what string
	if r.Kind == "diagram" {
		text, what = r.Path, "path of "
	} else {
		var rd opsnotes.ReadResp
		if err := call(c, "notes.read", opsnotes.IDReq{ID: r.ID}, &rd); err != nil {
			return err
		}
		if !raw && crypt.IsSealed([]byte(rd.Text)) {
			key, err := clicrypt.Unlock(c)
			if err != nil {
				return err
			}
			plain, err := crypt.Open([]byte(rd.Text), key)
			if err != nil {
				return fmt.Errorf("%s: %w", r.ID, err)
			}
			rd.Text = string(plain)
		}
		text = yankText(rd.Text, raw)
	}
	if err := copyText(text); err != nil {
		return err
	}
	if c.JSON {
		return c.PrintJSON(map[string]any{"id": r.ID, "bytes": len(text)})
	}
	fmt.Fprintf(c.Err, "yanked %s%s\n", what, r.Title)
	return nil
}

func yankCmd(c *cli.Ctx, args []string) error {
	fs := c.FlagSet("yank")
	raw := fs.Bool("raw", false, "copy the whole file, frontmatter included")
	pos, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	name, err := need(pos, "gote yank [--raw] <note>")
	if err != nil {
		return err
	}
	r, err := resolve(c, name)
	if err != nil {
		return err
	}
	return yankRef(c, r, *raw)
}

func init() {
	cli.Register(cli.Command{Name: "yank", Aliases: []string{"y"}, Summary: "copy a note's body to the clipboard (--raw: whole file; drawings: path)",
		Usage: "gote yank [--raw] <note>", Run: yankCmd})
}
