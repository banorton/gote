package crypt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"

	"github.com/banorton/gote/internal/cli"
	"github.com/banorton/gote/internal/crypt"
	"github.com/banorton/gote/internal/index"
	"github.com/banorton/gote/internal/ops"
	opsnotes "github.com/banorton/gote/internal/ops/notes"
	"github.com/banorton/gote/internal/paths"
)

// RunEditor runs the editor on file with extra arguments before it.
type RunEditor func(file string, extra ...string) error

// quietVim stops vim and neovim from writing buffer text anywhere but the file:
// no swap (-n), no shada/viminfo (-i NONE), no undo or backup files.
var quietVim = []string{"-n", "-i", "NONE", "-c", "silent! set noundofile nobackup nowritebackup"}

func editorArgs(bin string) (args []string, known bool) {
	switch filepath.Base(bin) {
	case "nvim", "vim":
		return quietVim, true
	case "vi":
		// vi may be nvi or busybox, which reject these flags.
		if out, err := exec.Command(bin, "--version").Output(); err == nil && bytes.HasPrefix(out, []byte("VIM")) {
			return quietVim, true
		}
	}
	return nil, false
}

// session is a private directory holding one decrypted note while the editor
// has it. The flock on its lock file tells a live session from a crashed one.
type session struct {
	dir, file string
	lock      *os.File
}

type sessionMeta struct {
	ID   string `json:"id"`
	File string `json:"file"`
	Sum  string `json:"sum"`
}

func editRoot() (string, error) {
	st, err := paths.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(st, "edit"), nil
}

func flock(p string, how int) (*os.File, error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func newSession(id string, plain []byte) (s *session, err error) {
	root, err := editRoot()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	// Held so a concurrent Recover cannot see the directory before its lock.
	all, err := flock(filepath.Join(root, ".lock"), syscall.LOCK_EX)
	if err != nil {
		return nil, err
	}
	defer all.Close()
	dir, err := os.MkdirTemp(root, "s")
	if err != nil {
		return nil, err
	}
	s = &session{dir: dir, file: filepath.Join(dir, path.Base(id))}
	defer func() {
		if err != nil {
			s.remove()
		}
	}()
	if s.lock, err = flock(filepath.Join(dir, ".lock"), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	meta, err := json.Marshal(sessionMeta{ID: id, File: path.Base(id), Sum: index.Hash(plain)})
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(dir, ".meta"), meta, 0o600); err != nil {
		return nil, err
	}
	return s, os.WriteFile(s.file, plain, 0o600)
}

// close deletes the session. It holds the root lock: Recover would otherwise
// recreate the lock file in a directory that is half removed.
func (s *session) close() error {
	all, err := flock(filepath.Join(filepath.Dir(s.dir), ".lock"), syscall.LOCK_EX)
	if err != nil {
		return errors.Join(err, s.remove())
	}
	defer all.Close()
	return s.remove()
}

func (s *session) remove() error {
	err := os.RemoveAll(s.dir)
	if s.lock != nil {
		s.lock.Close()
	}
	return err
}

// Edit decrypts the note at path into a private file, runs the editor on it and
// writes the result back encrypted. Edits that cannot be written back are kept
// as an encrypted copy next to the note.
func Edit(c *cli.Ctx, id, path, editor string, run RunEditor) (err error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	key, err := Unlock(c)
	if err != nil {
		return err
	}
	plain, err := crypt.Open(src, key)
	if err != nil {
		return fmt.Errorf("%s: %w", id, err)
	}
	extra, known := editorArgs(editor)
	if !known {
		fmt.Fprintf(c.Err, "gote: warning: %s may keep its own copies of what you type (backups, undo, history); gote can only turn that off in vim and nvim\n", editor)
	}
	s, err := newSession(id, plain)
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if keep {
			s.lock.Close()
			return
		}
		if cerr := s.close(); cerr != nil && err == nil {
			err = fmt.Errorf("remove decrypted copy: %w", cerr)
		}
	}()

	// A closed terminal or ctrl-c must not kill gote before it has encrypted
	// the edits and removed the plaintext.
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(sig)

	start := time.Now()
	runErr := run(s.file, extra...)
	edited, err := os.ReadFile(s.file)
	if err == nil && runErr == nil && !known && time.Since(start) < 2*time.Second && bytes.Equal(edited, plain) {
		// Window editors return at once while the file is still open.
		if _, perr := ReadPassphrase(fmt.Sprintf("%s returned already. Press Enter when you have saved and closed the note: ", editor)); perr == nil {
			edited, err = os.ReadFile(s.file)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return errors.Join(runErr, fmt.Errorf("the editor removed its file; %s is unchanged", id))
	}
	if err != nil {
		return errors.Join(runErr, err)
	}
	if bytes.Equal(edited, plain) {
		return runErr
	}
	if serr := save(c, id, src, edited, key.Recipient()); serr != nil {
		var kept *keptError
		if !errors.As(serr, &kept) {
			keep = true
			serr = fmt.Errorf("%w\nyour edits are still in %s, NOT encrypted; the next gote command will retry", serr, s.file)
		}
		return errors.Join(runErr, serr)
	}
	return runErr
}

// keptError means the note was not updated but the edits are safe.
type keptError struct{ msg string }

func (e *keptError) Error() string { return e.msg }

func save(c *cli.Ctx, id string, src, edited []byte, rcpt age.Recipient) error {
	sealed, err := crypt.Seal(edited, rcpt)
	if err != nil {
		return err
	}
	err = call(c, "notes.put", opsnotes.PutReq{ID: id, Data: sealed, Sum: index.Hash(src)}, nil)
	if err == nil {
		return nil
	}
	// A call can fail after the write landed, as when the server is replaced.
	if cur, rerr := os.ReadFile(filepath.Join(c.Cfg.NotesDir, filepath.FromSlash(id))); rerr == nil && bytes.Equal(cur, sealed) {
		return nil
	}
	cp, cerr := saveCopy(c, id, "conflict", sealed)
	if cerr != nil {
		return errors.Join(err, cerr)
	}
	return &keptError{fmt.Sprintf("%s was not updated (%v)\nyour edits are in %s, encrypted", id, err, cp)}
}

func saveCopy(c *cli.Ctx, id, label string, sealed []byte) (string, error) {
	base := strings.TrimSuffix(id, path.Ext(id)) + "_" + label + "_" + time.Now().Format("060102150405")
	for i := 0; ; i++ {
		cp := base + ".md"
		if i > 0 {
			cp = fmt.Sprintf("%s_%d.md", base, i)
		}
		err := call(c, "notes.put", opsnotes.PutReq{ID: cp, Data: sealed, Create: true}, nil)
		var oe *ops.Error
		if errors.As(err, &oe) && oe.Code == ops.CodeConflict && i < 20 {
			continue
		}
		return cp, err
	}
}

// Recover cleans up after editing sessions that died: changed text is saved as
// an encrypted copy, then the plaintext is removed.
func Recover(c *cli.Ctx) error {
	root, err := editRoot()
	if err != nil {
		return err
	}
	if es, err := os.ReadDir(root); err != nil || len(es) < 2 {
		return nil // nothing beyond the lock file
	}
	all, err := flock(filepath.Join(root, ".lock"), syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer all.Close()
	es, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range es {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		lock, err := flock(filepath.Join(dir, ".lock"), syscall.LOCK_EX|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := recoverSession(c, dir); err != nil {
			errs = append(errs, fmt.Errorf("decrypted text is left in %s: %w", dir, err))
		}
		lock.Close()
	}
	return errors.Join(errs...)
}

func recoverSession(c *cli.Ctx, dir string) error {
	var m sessionMeta
	b, err := os.ReadFile(filepath.Join(dir, ".meta"))
	if errors.Is(err, fs.ErrNotExist) {
		return os.RemoveAll(dir) // died before any plaintext was written
	}
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return os.RemoveAll(dir)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	text, err := os.ReadFile(filepath.Join(dir, filepath.Base(m.File)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && len(text) > 0 && index.Hash(text) != m.Sum {
		rcpt, err := crypt.Recipient()
		if err != nil {
			return err
		}
		sealed, err := crypt.Seal(text, rcpt)
		if err != nil {
			return err
		}
		cp, err := saveCopy(c, m.ID, "recovered", sealed)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.Err, "gote: an interrupted edit of %s was saved, encrypted, as %s\n", m.ID, cp)
	}
	return os.RemoveAll(dir)
}

func init() {
	cli.OnConnect(func(c *cli.Ctx, _ string) {
		if err := Recover(c); err != nil {
			fmt.Fprintf(c.Err, "gote: warning: %v\n", err)
		}
	})
}
