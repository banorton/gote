// Package tty answers whether a stream is a terminal.
package tty

import (
	"io"
	"os"

	"golang.org/x/term"
)

// IsTerminal reports whether w is a terminal file.
func IsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// Stdin reports whether standard input is a terminal.
func Stdin() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// Interactive reports whether both standard input and output are terminals.
func Interactive() bool { return Stdin() && IsTerminal(os.Stdout) }
