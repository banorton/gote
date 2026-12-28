package crypt

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"

	"github.com/banorton/gote/internal/cli"
	"github.com/banorton/gote/internal/crypt"
)

type prompt struct {
	t     *testing.T
	pass  string
	asked int
	clock time.Time
}

func newPrompt(t *testing.T) *prompt {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := os.Mkdir(filepath.Join(cfg, "gote"), 0o700); err != nil {
		t.Fatal(err)
	}
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	r, err := age.NewScryptRecipient("pw")
	if err != nil {
		t.Fatal(err)
	}
	r.SetWorkFactor(10)
	var buf bytes.Buffer
	aw := armor.NewWriter(&buf)
	w, err := age.Encrypt(aw, r)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, id.String())
	if err := errors.Join(w.Close(), aw.Close(),
		os.WriteFile(crypt.IdentityPath(), buf.Bytes(), 0o600),
		os.WriteFile(crypt.RecipientPath(), []byte(id.Recipient().String()), 0o644)); err != nil {
		t.Fatal(err)
	}

	p := &prompt{t: t, clock: time.Unix(1_800_000_000, 0)}
	tty, read, clock := IsTTY, ReadPassphrase, now
	t.Cleanup(func() { IsTTY, ReadPassphrase, now = tty, read, clock })
	IsTTY = func(io.Writer) bool { return true }
	now = func() time.Time { return p.clock }
	ReadPassphrase = func(string) (string, error) {
		p.asked++
		return p.pass, nil
	}
	return p
}

// unlock runs one command's worth of prompts and checks how many there were.
func (p *prompt) unlock(pass string, wantAsked int) error {
	p.t.Helper()
	p.pass, p.asked = pass, 0
	_, err := Unlock(&cli.Ctx{Out: io.Discard, Err: io.Discard})
	if p.asked != wantAsked {
		p.t.Fatalf("asked %d times, want %d (err %v)", p.asked, wantAsked, err)
	}
	return err
}

func (p *prompt) wantLocked(err error, wait string) {
	p.t.Helper()
	if err == nil || !strings.Contains(err.Error(), "try again in "+wait) {
		p.t.Fatalf("err %v, want locked for %s", err, wait)
	}
}

func TestLockoutAcrossCommands(t *testing.T) {
	p := newPrompt(t)
	if err := p.unlock("no", 3); !errors.Is(err, crypt.ErrPassphrase) {
		t.Fatal(err)
	}
	p.wantLocked(p.unlock("no", 2), "5m0s")
	p.clock = p.clock.Add(2 * time.Minute)
	p.wantLocked(p.unlock("pw", 0), "3m0s")
	p.clock = p.clock.Add(3 * time.Minute)
	if err := p.unlock("no", 3); !errors.Is(err, crypt.ErrPassphrase) {
		t.Fatal("the count did not restart after the lockout:", err)
	}
}

func TestSuccessResetsFailures(t *testing.T) {
	p := newPrompt(t)
	for range 3 {
		if err := p.unlock("no", 3); !errors.Is(err, crypt.ErrPassphrase) {
			t.Fatal(err)
		}
		if err := p.unlock("pw", 1); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLockoutSurvivesBadStateAndClock(t *testing.T) {
	p := newPrompt(t)
	p.unlock("no", 3)
	p.unlock("no", 2)
	p.clock = p.clock.Add(-24 * time.Hour)
	if err := p.unlock("pw", 1); err != nil {
		t.Fatal("a clock set back must not extend the lockout:", err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("XDG_STATE_HOME"), "gote", "passphrase.lock"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := p.unlock("pw", 1); err != nil {
		t.Fatal(err)
	}
}
