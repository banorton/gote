package notes

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/banorton/gote/internal/cli"
	_ "github.com/banorton/gote/internal/excal"
	"github.com/banorton/gote/internal/tui/menu"
)

func fakeClipboard(t *testing.T) *[]string {
	t.Helper()
	var got []string
	old := copyText
	copyText = func(s string) error { got = append(got, s); return nil }
	t.Cleanup(func() { copyText = old })
	return &got
}

func (s *sandbox) runErr(args ...string) (int, string, string) {
	s.t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		s.t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	code, out := s.run(args...)
	w.Close()
	os.Stderr = old
	return code, out, <-done
}

func TestYankText(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"no frontmatter", "hello\nworld\n", "hello\nworld\n"},
		{"frontmatter", "---\ntags: [x]\n---\nbody\n", "body\n"},
		{"single leading blank line", "---\ntags: [x]\n---\n\nbody\n", "body\n"},
		{"only one blank line trimmed", "---\na: 1\n---\n\n\nbody\n", "\nbody\n"},
		{"crlf blank", "---\r\na: 1\r\n---\r\n\r\nbody\r\n", "body\r\n"},
	}
	for _, c := range cases {
		if got := yankText(c.in, false); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	raw := "---\na: 1\n---\n\nbody\n"
	if yankText(raw, true) != raw {
		t.Fatal("raw keeps everything")
	}
}

func TestYankCommand(t *testing.T) {
	s := newSandbox(t)
	got := fakeClipboard(t)
	s.write("a.md", "---\ntags: [x]\n---\n\nhello body\n")
	code, out, errs := s.runErr("yank", "a")
	if code != 0 || out != "" || !strings.HasSuffix(strings.TrimSpace(errs), "yanked a") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if len(*got) != 1 || (*got)[0] != "hello body\n" {
		t.Fatalf("%q", *got)
	}
	code, out = s.run("--json", "yank", "a", "--raw")
	var r struct {
		ID    string `json:"id"`
		Bytes int    `json:"bytes"`
	}
	raw := "---\ntags: [x]\n---\n\nhello body\n"
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != 0 || r.ID != "a.md" || r.Bytes != len(raw) {
		t.Fatalf("%d %q %+v %v", code, out, r, err)
	}
	if (*got)[1] != raw {
		t.Fatalf("raw: %q", (*got)[1])
	}
	if code, _ = s.run("y", "a"); code != 0 || len(*got) != 3 {
		t.Fatalf("alias y: %d", code)
	}
}

func TestYankMissingNote(t *testing.T) {
	s := newSandbox(t)
	got := fakeClipboard(t)
	if code, _ := s.run("yank", "nope"); code == 0 || len(*got) != 0 {
		t.Fatalf("exit %d, copied %v", code, *got)
	}
	if code, _ := s.run("yank"); code != 2 {
		t.Fatalf("usage exit %d", code)
	}
}

func TestYankDiagramCopiesPath(t *testing.T) {
	s := newSandbox(t)
	got := fakeClipboard(t)
	fx, err := os.ReadFile("../../excal/testdata/valid.excalidraw")
	if err != nil {
		t.Fatal(err)
	}
	s.write("diagrams/d.excalidraw", string(fx))
	code, out := s.run("--json", "yank", "d")
	if code != 0 || len(*got) != 1 || (*got)[0] != s.notes+"/diagrams/d.excalidraw" {
		t.Fatalf("%d %q %q", code, out, *got)
	}
	_, _, errs := s.runErr("yank", "d")
	if !strings.Contains(errs, "yanked path of") {
		t.Fatalf("status should say the path was copied: %q", errs)
	}
}

func TestListerYankShortcutsPreselectYank(t *testing.T) {
	s := newSandbox(t)
	got := fakeClipboard(t)
	s.write("a.md", "---\ntags: [x]\n---\nbody a\n")
	s.run("a")
	s.run("pin", "a")
	var initial menu.Action
	old := runMenu
	runMenu = func(items []menu.Item, a menu.Action, acts []menu.Action) (menu.Item, menu.Action, error) {
		initial = a
		return items[0], a, nil
	}
	t.Cleanup(func() { runMenu = old })
	for _, c := range [][]string{{"ry"}, {"sy", "a"}, {"ty", "x"}, {"py"}} {
		initial = ""
		*got = nil
		if code, _ := s.run(c...); code != 0 || initial != "yank" || len(*got) != 1 || (*got)[0] != "body a\n" {
			t.Errorf("%v: exit %d action %q copied %q", c, code, initial, *got)
		}
		if cmd, ok := cli.Lookup(c[0]); !ok || cmd.Name != c[0] {
			t.Errorf("%s not registered", c[0])
		}
	}
}

func TestMenuOffersYank(t *testing.T) {
	for _, a := range allActions {
		if a == "yank" {
			return
		}
	}
	t.Fatal("allActions lacks yank")
}
