// Package crypt holds the encryption commands and the editing of encrypted
// notes. Decryption happens only here, in the command the user runs: the
// private key and passphrase never reach an op or the server.
package crypt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"filippo.io/age"
	"golang.org/x/term"

	"github.com/banorton/gote/internal/cli"
	"github.com/banorton/gote/internal/crypt"
	"github.com/banorton/gote/internal/tty"
)

// IsTTY reports whether output is a terminal; tests replace it.
var IsTTY = tty.IsTerminal

// ReadPassphrase asks on the controlling terminal; tests replace it.
var ReadPassphrase = func(prompt string) (string, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", errors.New("a passphrase is needed and there is no terminal to ask on")
	}
	defer f.Close()
	fd := int(f.Fd())
	old, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	// Dying at the prompt must not leave the terminal with echo off.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sig)
	type answer struct {
		b   []byte
		err error
	}
	done := make(chan answer, 1)
	fmt.Fprint(f, prompt)
	go func() {
		b, err := term.ReadPassword(fd)
		done <- answer{b, err}
	}()
	select {
	case a := <-done:
		fmt.Fprintln(f)
		return string(a.b), a.err
	case <-sig:
		term.Restore(fd, old)
		fmt.Fprintln(f)
		return "", errors.New("interrupted")
	}
}

// CheckTerminal refuses to decrypt for anything but a person at a terminal, so
// plaintext never reaches a pipe or an agent.
func CheckTerminal(c *cli.Ctx) error {
	if c.JSON || !IsTTY(c.Out) {
		return errors.New("encrypted notes are only decrypted on a terminal, not with --json or piped output")
	}
	return nil
}

// Unlock asks for the passphrase, up to three times, unless too many wrong ones
// have locked it.
func Unlock(c *cli.Ctx) (*age.HybridIdentity, error) {
	if err := CheckTerminal(c); err != nil {
		return nil, err
	}
	if _, err := os.Stat(crypt.IdentityPath()); err != nil {
		_, err := crypt.Unlock("")
		return nil, err
	}
	if err := checkLockout(); err != nil {
		return nil, err
	}
	for try := 1; ; try++ {
		pass, err := ReadPassphrase("Passphrase: ")
		if err != nil {
			return nil, err
		}
		id, err := attempt(pass)
		if err == nil || !errors.Is(err, crypt.ErrPassphrase) || try == 3 {
			return id, err
		}
		fmt.Fprintln(c.Err, "wrong passphrase, try again")
	}
}

func call(c *cli.Ctx, op string, req, resp any) error {
	return c.Client.Call(context.Background(), op, req, resp)
}
