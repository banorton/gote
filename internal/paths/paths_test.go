package paths

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/cfg")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if got := ConfigDir(); got != "/cfg/gote" {
		t.Fatal(got)
	}
	sd, err := StateDir()
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(sd)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("%v %v", err, st)
	}
	db, _ := DBPath()
	sock, _ := SocketPath()
	if db != filepath.Join(sd, "gote.db") || sock != filepath.Join(sd, "gote.sock") {
		t.Fatal(db, sock)
	}
}

func TestDefaults(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/home/u")
	if got := ConfigDir(); got != "/home/u/.config/gote" {
		t.Fatal(got)
	}
	t.Setenv("XDG_STATE_HOME", "")
	if got := stateBase(); got != "/home/u/.local/state/gote" {
		t.Fatal(got)
	}
}

func TestStateDirTightensMode(t *testing.T) {
	x := t.TempDir()
	t.Setenv("XDG_STATE_HOME", x)
	d := filepath.Join(x, "gote")
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := StateDir(); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(d)
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v", st.Mode())
	}
}

func TestStateDirRejectsSymlinkAndFile(t *testing.T) {
	x := t.TempDir()
	t.Setenv("XDG_STATE_HOME", x)
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(x, "gote")); err != nil {
		t.Fatal(err)
	}
	if _, err := StateDir(); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlink: %v", err)
	}
	y := t.TempDir()
	t.Setenv("XDG_STATE_HOME", y)
	os.WriteFile(filepath.Join(y, "gote"), nil, 0o600)
	if _, err := StateDir(); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("file: %v", err)
	}
}
