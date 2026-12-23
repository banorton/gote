package crypt

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"filippo.io/age"

	"github.com/banorton/gote/internal/cli"
	"github.com/banorton/gote/internal/crypt"
	"github.com/banorton/gote/internal/index"
	"github.com/banorton/gote/internal/note"
	opsnotes "github.com/banorton/gote/internal/ops/notes"
)

func initCmd(c *cli.Ctx, args []string) error {
	if len(args) != 1 || args[0] != "init" {
		return cli.Usagef("usage: gote crypt init")
	}
	if err := CheckTerminal(c); err != nil {
		return errors.New("crypt init asks for a passphrase and needs a terminal")
	}
	for _, p := range []string{crypt.IdentityPath(), crypt.RecipientPath()} {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("%s already exists; notes may depend on it, so it is never replaced", p)
		}
	}
	pass, err := ReadPassphrase("New passphrase: ")
	if err != nil {
		return err
	}
	if pass == "" {
		return errors.New("empty passphrase")
	}
	again, err := ReadPassphrase("Repeat it: ")
	if err != nil {
		return err
	}
	if again != pass {
		return errors.New("the passphrases differ")
	}
	if err := crypt.Init(pass); err != nil {
		return err
	}
	fmt.Fprintf(c.Out, "private key: %s (protected by the passphrase)\npublic key:  %s\n\nBack up both files and the passphrase somewhere other than this machine.\nIf either the private key or the passphrase is lost, encrypted notes cannot be read again.\n",
		crypt.IdentityPath(), crypt.RecipientPath())
	return nil
}

func convert(name string, sealed bool, apply func(src []byte, id *age.HybridIdentity) ([]byte, error), after func(*cli.Ctx, opsnotes.Ref)) func(*cli.Ctx, []string) error {
	return func(c *cli.Ctx, args []string) error {
		ref := strings.TrimSpace(strings.Join(args, " "))
		if ref == "" {
			return cli.Usagef("usage: gote %s <note>", name)
		}
		var r opsnotes.Ref
		if err := call(c, "notes.resolve", opsnotes.ResolveReq{Ref: ref}, &r); err != nil {
			return err
		}
		if r.Kind != note.KindNote {
			return fmt.Errorf("%s is a drawing; only notes can be encrypted", r.ID)
		}
		src, err := os.ReadFile(r.Path)
		if err != nil {
			return err
		}
		if crypt.IsSealed(src) == sealed {
			if sealed {
				return fmt.Errorf("%s is already encrypted", r.ID)
			}
			return fmt.Errorf("%s is not encrypted", r.ID)
		}
		// Encrypting needs only the public key, but it replaces the only
		// readable copy: prove the private key works first.
		id, err := Unlock(c)
		if err != nil {
			return err
		}
		out, err := apply(src, id)
		if err != nil {
			return fmt.Errorf("%s: %w", r.ID, err)
		}
		var resp opsnotes.PutResp
		if err := call(c, "notes.put", opsnotes.PutReq{ID: r.ID, Data: out, Sum: index.Hash(src), Purge: sealed}, &resp); err != nil {
			return err
		}
		if resp.Warning != "" {
			fmt.Fprintf(c.Err, "gote: warning: %s\n", resp.Warning)
		}
		fmt.Fprintf(c.Out, "%sed %s\n", name, r.ID)
		after(c, r)
		return nil
	}
}

// warnCopies lists places that may still hold the text from before encryption.
func warnCopies(c *cli.Ctx, r opsnotes.Ref) {
	dir := c.Cfg.NotesDir
	var w []string
	if out, err := exec.Command("git", "-C", dir, "log", "-1", "--format=%h", "--", filepath.FromSlash(r.ID)).Output(); err == nil && len(out) > 0 {
		w = append(w, "git history, and its remote if it was pushed")
	}
	var trash []opsnotes.TrashEntry
	if err := call(c, "notes.trash", nil, &trash); err == nil {
		for _, t := range trash {
			if t.OriginalID == r.ID {
				w = append(w, "the gote trash ("+t.TrashPath+")")
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".obsidian")); err == nil {
		w = append(w, "Obsidian's file recovery snapshots")
	}
	w = append(w, "your editor's undo and backup files, and any backups")
	fmt.Fprintln(c.Err, "The title, tags and other frontmatter stay readable. The old text may survive in:")
	for _, s := range w {
		fmt.Fprintln(c.Err, "  - "+s)
	}
}

func init() {
	cli.Register(cli.Command{Name: "crypt", Summary: "set up note encryption: `crypt init` creates the key pair",
		Usage: "gote crypt init", Run: initCmd})
	cli.Register(cli.Command{Name: "encrypt", Summary: "encrypt a note's body (frontmatter stays readable)", Usage: "gote encrypt <note>",
		Run: convert("encrypt", true, func(src []byte, id *age.HybridIdentity) ([]byte, error) {
			return crypt.Seal(src, id.Recipient())
		}, warnCopies)})
	cli.Register(cli.Command{Name: "decrypt", Summary: "turn an encrypted note back into plain text", Usage: "gote decrypt <note>",
		Run: convert("decrypt", false, func(src []byte, id *age.HybridIdentity) ([]byte, error) {
			return crypt.Open(src, id)
		}, func(*cli.Ctx, opsnotes.Ref) {})})
}
