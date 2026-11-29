// Package clipboard copies text to the system clipboard by shelling out to the
// platform tool, falling back to an OSC 52 terminal escape.
package clipboard

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Env holds everything Copy touches, so tests can fake it.
type Env struct {
	GOOS     string
	Getenv   func(string) string
	LookPath func(string) (string, error)
	Run      func(name string, args []string, stdin string) error
	IsTTY    func() bool
	OpenTTY  func() (io.WriteCloser, error)
}

// Copy puts text on the clipboard.
func Copy(text string) error { return CopyWith(systemEnv(), text) }

func systemEnv() Env {
	return Env{
		GOOS:     runtime.GOOS,
		Getenv:   os.Getenv,
		LookPath: exec.LookPath,
		Run: func(name string, args []string, stdin string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdin = strings.NewReader(stdin)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
			}
			return nil
		},
		IsTTY: func() bool {
			for _, f := range []*os.File{os.Stdout, os.Stderr} {
				if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
					return true
				}
			}
			return false
		},
		OpenTTY: func() (io.WriteCloser, error) {
			return os.OpenFile("/dev/tty", os.O_WRONLY, 0)
		},
	}
}

type tool struct {
	name string
	args []string
}

func candidates(e Env) []tool {
	if e.GOOS == "darwin" {
		return []tool{{"pbcopy", nil}}
	}
	var ts []tool
	if e.Getenv("WAYLAND_DISPLAY") != "" {
		ts = append(ts, tool{"wl-copy", nil})
	}
	return append(ts,
		tool{"xclip", []string{"-selection", "clipboard"}},
		tool{"xsel", []string{"--clipboard", "--input"}})
}

// CopyWith is Copy with an explicit environment. A tool that is installed but
// fails is skipped in favour of the next one; its error is reported if none
// succeed.
func CopyWith(e Env, text string) error {
	var failures []error
	for _, t := range candidates(e) {
		if _, err := e.LookPath(t.name); err != nil {
			continue
		}
		err := e.Run(t.name, t.args, text)
		if err == nil {
			return nil
		}
		failures = append(failures, err)
	}
	if e.IsTTY() {
		w, err := e.OpenTTY()
		if err == nil {
			defer w.Close()
			_, err = fmt.Fprintf(w, "\x1b]52;c;%s\a", base64.StdEncoding.EncodeToString([]byte(text)))
		}
		if err == nil {
			return nil
		}
		failures = append(failures, fmt.Errorf("osc52: %w", err))
	}
	if len(failures) > 0 {
		return fmt.Errorf("clipboard: %w", errors.Join(failures...))
	}
	return errors.New("no clipboard tool found (install wl-clipboard or xclip)")
}
