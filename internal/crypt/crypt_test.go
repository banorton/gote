package crypt

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

func setup(t *testing.T) *age.HybridIdentity {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(IdentityPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Init("pw"); err != nil {
		t.Fatal(err)
	}
	id, err := Unlock("pw")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSealOpenRoundTrip(t *testing.T) {
	id := setup(t)
	for _, src := range []string{
		"", "x", "body\n", "---\ntitle: T\n---\nbody\n", "---\ntitle: T\n---\n", "---\ntitle: T\n---",
		"---\r\ntitle: T\r\n---\r\nbody\r\n", "---\nt: 1\n---\n---\nlooks: like\n---\nfrontmatter\n",
		"---\nunclosed: 1\nbody", "bad utf8 \xff\xfe\x00", strings.Repeat("long line ", 200000),
	} {
		sealed, err := Seal([]byte(src), id.Recipient())
		if err != nil {
			t.Fatal(err)
		}
		if !IsSealed(sealed) {
			t.Fatalf("%.40q: result is not recognized as sealed", src)
		}
		got, err := Open(sealed, id)
		if err != nil {
			t.Fatalf("%.40q: %v", src, err)
		}
		if string(got) != src && string(got) != src+"\n" {
			t.Fatalf("%.40q came back as %.60q", src, got)
		}
		crlf := bytes.ReplaceAll(bytes.ReplaceAll(sealed, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
		if _, err := Open(crlf, id); !IsSealed(crlf) || err != nil {
			t.Fatalf("%.40q: after CRLF conversion: %v", src, err)
		}
	}
}

func TestOpenKeepsFrontmatterLookalikeInBody(t *testing.T) {
	id := setup(t)
	sealed, err := Seal([]byte("---\na: 1\n---\n---\npin: 1234\n---\nx"), id.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	_, body := split(sealed)
	plain, err := Open(body, id) // frontmatter deleted by another editor
	if err != nil {
		t.Fatal(err)
	}
	again, err := Seal(plain, id.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(again, []byte("1234")) {
		t.Fatalf("secret resealed as frontmatter: %q", again)
	}
}

func TestDamagedBlockFailsAndStaysSealed(t *testing.T) {
	id := setup(t)
	sealed, err := Seal([]byte("secret body\n"), id.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	flipped := bytes.Clone(sealed)
	i := len(flipped) - 60
	if flipped[i] == 'A' {
		flipped[i] = 'B'
	} else {
		flipped[i] = 'A'
	}
	for name, bad := range map[string][]byte{
		"truncated": sealed[:len(sealed)/2], "appended": append(bytes.Clone(sealed), "text"...), "flipped": flipped,
	} {
		if !IsSealed(bad) {
			t.Errorf("%s: no longer recognized as sealed", name)
		}
		if _, err := Open(bad, id); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
}

func TestKeyFiles(t *testing.T) {
	setup(t)
	if _, err := Unlock("nope"); !errors.Is(err, ErrPassphrase) {
		t.Fatalf("%v", err)
	}
	if err := Init("pw"); err == nil {
		t.Fatal("Init replaced an existing key")
	}
	if st, err := os.Stat(IdentityPath()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st.Mode(), err)
	}
	other, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(RecipientPath(), []byte(other.Recipient().String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Unlock("pw"); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Fatalf("mismatched pair accepted: %v", err)
	}
	os.Remove(IdentityPath())
	if _, err := Unlock("pw"); err == nil || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("%v", err)
	}
}
