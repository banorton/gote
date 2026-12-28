package crypt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"filippo.io/age"

	"github.com/banorton/gote/internal/crypt"
	"github.com/banorton/gote/internal/paths"
)

const (
	maxFailures = 5
	lockoutTime = 5 * time.Minute
)

var now = time.Now // tests replace it

// failures counts wrong passphrases in a row, across commands. The count lapses
// lockoutTime after the last one.
type failures struct {
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
}

func openFailures() (*os.File, failures, error) {
	st, err := paths.StateDir()
	if err != nil {
		return nil, failures{}, err
	}
	f, err := flock(filepath.Join(st, "passphrase.lock"), syscall.LOCK_EX)
	if err != nil {
		return nil, failures{}, err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		f.Close()
		return nil, failures{}, err
	}
	var n failures
	// An empty or half-written file counts as no failures. So does a time in the
	// future: a clock set back must not lock the user out for longer.
	if json.Unmarshal(b, &n) != nil || now().Before(n.Last) || now().Sub(n.Last) >= lockoutTime {
		n = failures{}
	}
	return f, n, nil
}

func (n failures) save(f *os.File) error {
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteAt(b, 0)
	return err
}

func (n failures) locked() error {
	if n.Count < maxFailures {
		return nil
	}
	wait := (lockoutTime - now().Sub(n.Last)).Round(time.Second)
	return fmt.Errorf("%d wrong passphrases: try again in %s", maxFailures, wait)
}

func checkLockout() error {
	f, n, err := openFailures()
	if err != nil {
		return err
	}
	defer f.Close()
	return n.locked()
}

// attempt tries one passphrase. The failure is saved before the check, so
// interrupting it does not give a free try.
func attempt(pass string) (*age.HybridIdentity, error) {
	f, before, err := openFailures()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := before.locked(); err != nil {
		return nil, err
	}
	after := failures{Count: before.Count + 1, Last: now()}
	if err := after.save(f); err != nil {
		return nil, err
	}
	id, err := crypt.Unlock(pass)
	switch {
	case err == nil:
		return id, failures{}.save(f)
	case !errors.Is(err, crypt.ErrPassphrase):
		return nil, errors.Join(err, before.save(f))
	}
	if lerr := after.locked(); lerr != nil {
		return nil, lerr
	}
	return nil, err
}
