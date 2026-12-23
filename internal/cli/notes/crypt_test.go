package notes

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"

	clicrypt "github.com/banorton/gote/internal/cli/crypt"
	"github.com/banorton/gote/internal/crypt"
)

const secret = "xylophone"

func cryptSandbox(t *testing.T) *sandbox {
	t.Helper()
	s := newSandbox(t)
	tty, read := clicrypt.IsTTY, clicrypt.ReadPassphrase
	clicrypt.IsTTY = func(io.Writer) bool { return true }
	clicrypt.ReadPassphrase = func(string) (string, error) { return "pw", nil }
	t.Cleanup(func() { clicrypt.IsTTY, clicrypt.ReadPassphrase = tty, read })
	writeCheapKey(t)
	return s
}

// writeCheapKey is crypt.Init with a minimal scrypt cost, which would otherwise
// dominate these tests.
func writeCheapKey(t *testing.T) {
	t.Helper()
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
}

func (s *sandbox) editor(script string) {
	s.t.Helper()
	p := filepath.Join(s.t.TempDir(), "ed")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		s.t.Fatal(err)
	}
	s.t.Setenv("EDITOR", p)
}

func (s *sandbox) state() string { return filepath.Join(os.Getenv("XDG_STATE_HOME"), "gote") }

// leaks lists files under the notes and state directories containing the secret.
func (s *sandbox) leaks() []string {
	var out []string
	for _, root := range []string{s.notes, s.state()} {
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), secret) {
					out = append(out, p)
				}
			}
			return nil
		})
	}
	return out
}

func (s *sandbox) must(args ...string) string {
	s.t.Helper()
	code, out := s.run(append([]string{"--no-server"}, args...)...)
	if code != 0 {
		s.t.Fatalf("gote %v: exit %d: %s", args, code, out)
	}
	return out
}

func (s *sandbox) plain(rel string) string {
	s.t.Helper()
	id, err := crypt.Unlock("pw")
	if err != nil {
		s.t.Fatal(err)
	}
	b, err := crypt.Open([]byte(s.read(rel)), id)
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

func TestEncryptRemovesPlaintextEverywhere(t *testing.T) {
	s := cryptSandbox(t)
	for i := range 40 {
		s.write("other"+string(rune('a'+i%26))+string(rune('a'+i/26))+".md", strings.Repeat("filler text ", 300))
	}
	s.write("n.md", "---\ntitle: Kept\ntags: [t]\n---\n# "+secret+"\nold "+secret+"\n- [ ] "+secret+"\n")
	s.must("status")
	if len(s.leaks()) < 2 {
		t.Fatal("test is blind: the index should hold the text before encryption")
	}
	s.must("encrypt", "n")
	if l := s.leaks(); len(l) > 0 {
		t.Fatalf("plaintext survives in %v", l)
	}
	if out := s.must("--json", "info", "n"); !strings.Contains(out, `"encrypted": true`) {
		t.Fatal(out)
	}
	if out := s.must("--json", "tag", "add", "found", "--query", "filler"); !strings.Contains(out, "otheraa.md") || strings.Contains(out, "n.md") {
		t.Fatalf("index broken by the purge: %s", out)
	}
	s.must("tag", "add", "more", "n")
	s.must("rename", "n", "-n", "m")
	s.must("duplicate", "m", "copy")
	for _, f := range []string{"m.md", "copy.md"} {
		if !strings.Contains(s.plain(f), "old "+secret) {
			t.Fatalf("%s lost its body", f)
		}
	}
	s.must("decrypt", "m")
	if got := s.read("m.md"); !strings.Contains(got, "old "+secret) || !strings.Contains(got, "more") {
		t.Fatalf("%q", got)
	}
}

func TestNewEncryptedAndEdit(t *testing.T) {
	s := cryptSandbox(t)
	s.editor(`for f; do :; done; echo "` + secret + `" >> "$f"`)
	s.must("new", "-e", "n")
	if l := s.leaks(); len(l) > 0 {
		t.Fatalf("plaintext in %v", l)
	}
	before := s.read("n.md")
	if got := s.plain("n.md"); !strings.Contains(got, secret) || !strings.HasPrefix(got, "---\ncreated: ") {
		t.Fatalf("%q", got)
	}
	s.editor("true")
	s.must("open", "n")
	if s.read("n.md") != before {
		t.Fatal("an edit without changes rewrote the note")
	}
}

func TestEditConflictKeepsBothVersions(t *testing.T) {
	s := cryptSandbox(t)
	s.write("n.md", "one\n")
	s.must("encrypt", "n")
	s.editor(`for f; do :; done; echo "` + secret + `" >> "$f"; printf 'changed elsewhere\n' > "` + s.notes + `/n.md"`)
	if code, _ := s.run("--no-server", "open", "n"); code == 0 {
		t.Fatal("conflict not reported")
	}
	if s.read("n.md") != "changed elsewhere\n" {
		t.Fatal("other change overwritten")
	}
	ms, _ := filepath.Glob(filepath.Join(s.notes, "n_conflict_*.md"))
	if len(ms) != 1 || !strings.Contains(s.plain(filepath.Base(ms[0])), secret) {
		t.Fatalf("edits lost: %v", ms)
	}
	if l := s.leaks(); len(l) > 0 {
		t.Fatalf("plaintext in %v", l)
	}
}

func TestEditorFailureStillSaves(t *testing.T) {
	s := cryptSandbox(t)
	s.write("n.md", "one\n")
	s.must("encrypt", "n")
	s.editor(`for f; do :; done; echo "` + secret + `" >> "$f"; exit 1`)
	if code, _ := s.run("--no-server", "open", "n"); code == 0 {
		t.Fatal("editor failure hidden")
	}
	if !strings.Contains(s.plain("n.md"), secret) || len(s.leaks()) > 0 {
		t.Fatal("edits lost or leaked")
	}
}

func TestRecoverCrashedSession(t *testing.T) {
	s := cryptSandbox(t)
	d := filepath.Join(s.state(), "edit", "s1")
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(s.state(), "edit", ".lock"), nil, 0o600)
	os.WriteFile(filepath.Join(d, ".meta"), []byte(`{"id":"sub/n.md","file":"n.md","sum":"0"}`), 0o600)
	os.WriteFile(filepath.Join(d, "n.md"), []byte(secret), 0o600)
	s.must("status")
	ms, _ := filepath.Glob(filepath.Join(s.notes, "sub", "n_recovered_*.md"))
	if len(ms) != 1 || len(s.leaks()) > 0 {
		t.Fatalf("copies %v, leaks %v", ms, s.leaks())
	}
	if s.plain("sub/"+filepath.Base(ms[0])) != secret {
		t.Fatal("recovered text differs")
	}
}

func TestEncryptedNeedsTerminalAndPassphrase(t *testing.T) {
	s := cryptSandbox(t)
	s.write("n.md", secret+"\n")
	clicrypt.ReadPassphrase = func(string) (string, error) { return "wrong", nil }
	if code, _ := s.run("--no-server", "encrypt", "n"); code == 0 || s.read("n.md") != secret+"\n" {
		t.Fatal("encrypted without proving the key works")
	}
	clicrypt.ReadPassphrase = func(string) (string, error) { return "pw", nil }
	s.must("encrypt", "n")
	clicrypt.ReadPassphrase = func(string) (string, error) { return "", errors.New("must not ask") }
	if code, _ := s.run("--no-server", "--json", "decrypt", "n"); code == 0 {
		t.Fatal("--json decrypted")
	}
	if out := s.must("--json", "open", "n"); strings.Contains(out, secret) || !strings.Contains(out, "n.md") {
		t.Fatal(out)
	}
}
