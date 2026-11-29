package clipboard

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
)

type fake struct {
	have    map[string]bool
	env     map[string]string
	tty     bool
	ran     []string
	stdin   string
	failRun map[string]bool
	osc     bytes.Buffer
}

func (f *fake) Env(goos string) Env {
	return Env{
		GOOS:   goos,
		Getenv: func(k string) string { return f.env[k] },
		LookPath: func(n string) (string, error) {
			if f.have[n] {
				return "/bin/" + n, nil
			}
			return "", errors.New("not found")
		},
		Run: func(name string, args []string, stdin string) error {
			f.ran = append(f.ran, strings.Join(append([]string{name}, args...), " "))
			f.stdin = stdin
			if f.failRun[name] {
				return errors.New("boom")
			}
			return nil
		},
		IsTTY: func() bool { return f.tty },
		OpenTTY: func() (io.WriteCloser, error) {
			return nopCloser{&f.osc}, nil
		},
	}
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

func TestDarwinUsesPbcopy(t *testing.T) {
	f := &fake{have: map[string]bool{"pbcopy": true, "xclip": true}}
	if err := CopyWith(f.Env("darwin"), "hi"); err != nil {
		t.Fatal(err)
	}
	if len(f.ran) != 1 || f.ran[0] != "pbcopy" || f.stdin != "hi" {
		t.Fatalf("%v %q", f.ran, f.stdin)
	}
}

func TestLinuxOrder(t *testing.T) {
	all := map[string]bool{"wl-copy": true, "xclip": true, "xsel": true}
	f := &fake{have: all, env: map[string]string{"WAYLAND_DISPLAY": "wayland-0"}}
	if err := CopyWith(f.Env("linux"), "x"); err != nil || f.ran[0] != "wl-copy" {
		t.Fatalf("%v %v", err, f.ran)
	}
	f = &fake{have: all}
	if err := CopyWith(f.Env("linux"), "x"); err != nil || f.ran[0] != "xclip -selection clipboard" {
		t.Fatalf("no wayland -> xclip: %v %v", err, f.ran)
	}
	f = &fake{have: map[string]bool{"wl-copy": true, "xsel": true}}
	if err := CopyWith(f.Env("linux"), "x"); err != nil || f.ran[0] != "xsel --clipboard --input" {
		t.Fatalf("wl-copy skipped without WAYLAND_DISPLAY: %v %v", err, f.ran)
	}
}

func TestFailingToolFallsThrough(t *testing.T) {
	f := &fake{have: map[string]bool{"xclip": true, "xsel": true}, failRun: map[string]bool{"xclip": true}}
	if err := CopyWith(f.Env("linux"), "x"); err != nil {
		t.Fatal(err)
	}
	if len(f.ran) != 2 || f.ran[1] != "xsel --clipboard --input" {
		t.Fatal(f.ran)
	}
}

func TestOSC52WhenNoTool(t *testing.T) {
	f := &fake{tty: true}
	if err := CopyWith(f.Env("linux"), "héllo"); err != nil {
		t.Fatal(err)
	}
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("héllo")) + "\a"
	if f.osc.String() != want {
		t.Fatalf("%q", f.osc.String())
	}
}

func TestNoToolNoTTYErrors(t *testing.T) {
	f := &fake{}
	err := CopyWith(f.Env("linux"), "x")
	if err == nil || !strings.Contains(err.Error(), "no clipboard tool found (install wl-clipboard or xclip)") {
		t.Fatal(err)
	}
	if f.osc.Len() != 0 {
		t.Fatal("wrote OSC 52 without a tty")
	}
}
