package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFileAtomic(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "a.md")
	os.WriteFile(p, []byte("old"), 0o644)
	if err := WriteFileAtomic(p, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	b, _ := os.ReadFile(p)
	if string(b) != "new" || st.Mode().Perm() != 0o600 {
		t.Fatalf("%q %v", b, st.Mode())
	}
	if es, _ := os.ReadDir(d); len(es) != 1 {
		t.Fatalf("temp left behind: %v", es)
	}
	if err := WriteFileAtomic(filepath.Join(d, "missing", "x"), nil, 0o644); err == nil {
		t.Fatal("want error")
	}
}
