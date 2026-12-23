package notes

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/banorton/gote/internal/ops"
)

func TestQuickOpenAndSave(t *testing.T) {
	h := newHarness(t)
	var q PathResp
	h.must("quick.open", nil, &q)
	if q.Path != filepath.Join(h.dir, ".quick.md") || !h.exists(".quick.md") {
		t.Fatalf("%+v", q)
	}
	h.wantCode("quick.save", QuickSaveReq{Name: "saved"}, "invalid")
	h.write(".quick.md", "remember this\n")
	var r CreateResp
	h.must("quick.save", QuickSaveReq{Name: "saved"}, &r)
	if r.ID != "saved.md" || h.read("saved.md") != "---\ncreated: \""+h.iso()+"\"\ntags: []\naliases: []\n---\nremember this\n" {
		t.Fatalf("%+v %q", r, h.read("saved.md"))
	}
	if h.read(".quick.md") != "" {
		t.Fatal("quick not truncated")
	}
	h.write(".quick.md", "again\n")
	h.wantCode("quick.save", QuickSaveReq{Name: "saved"}, "conflict")
	if h.read(".quick.md") != "again\n" {
		t.Fatal("quick must survive a failed save")
	}
}

func TestDailyToday(t *testing.T) {
	h := newHarness(t)
	var r CreateResp
	h.must("daily.open", DailyReq{}, &r)
	want := "---\ncreated: \"" + h.iso() + "\"\ntags:\n  - daily\naliases: []\n---\n"
	if r.ID != "daily/260305_daily.md" || !r.Created || h.read(r.ID) != want {
		t.Fatalf("%+v %q", r, h.read(r.ID))
	}
	h.must("daily.open", DailyReq{}, &r)
	if r.Created || h.read(r.ID) != want {
		t.Fatal("second open must reuse")
	}
}

func TestDailyPastOpensExistingNeverCreates(t *testing.T) {
	h := newHarness(t)
	h.write("daily/260304_daily.md", "---\ntags: [daily]\n---\nyesterday\n")
	var r CreateResp
	h.must("daily.open", DailyReq{Offset: -1}, &r)
	if r.ID != "daily/260304_daily.md" || r.Created {
		t.Fatalf("%+v", r)
	}
	err := h.call("daily.open", DailyReq{Offset: -2}, &r)
	var oe *ops.Error
	if !errors.As(err, &oe) || oe.Code != ops.CodeNotFound || !strings.Contains(oe.Msg, "no daily note for 2026-03-03") {
		t.Fatalf("%v", err)
	}
	if h.exists("daily/260303_daily.md") {
		t.Fatal("past note was created")
	}
	if err := h.call("daily.open", DailyReq{Offset: 1}, &r); err == nil || h.exists("daily/260306_daily.md") {
		t.Fatalf("future note: %v", err)
	}
}

func TestDailyTemplateMergeKeepsDailyTag(t *testing.T) {
	h := newHarness(t)
	h.template("daily", "---\ntags: [daily]\nmood: ok\n---\n## Log\n")
	var r CreateResp
	h.must("daily.open", DailyReq{}, &r)
	if got, want := h.read(r.ID), "---\ntags: [daily]\nmood: ok\ncreated: \""+h.iso()+"\"\naliases: []\n---\n## Log\n"; got != want {
		t.Fatalf("%q", got)
	}
	h.now = h.now.AddDate(0, 0, 1)
	h.template("daily", "---\ntags: [journal, work]\n---\nbody\n")
	h.must("daily.open", DailyReq{}, &r)
	if got := h.read(r.ID); !strings.Contains(got, "journal") || !strings.Contains(got, "daily") || !strings.Contains(got, "work") {
		t.Fatalf("daily tag missing: %q", got)
	}
	h.now = h.now.AddDate(0, 0, 1)
	h.template("daily", "# no frontmatter\n")
	h.must("daily.open", DailyReq{}, &r)
	if got := h.read(r.ID); !strings.HasPrefix(got, "---\ncreated:") || !strings.Contains(got, "- daily") || !strings.HasSuffix(got, "# no frontmatter\n") {
		t.Fatalf("%q", got)
	}
}

func TestTemplates(t *testing.T) {
	h := newHarness(t)
	var l []string
	h.must("templates.list", nil, &l)
	if len(l) != 0 {
		t.Fatal(l)
	}
	h.template("b", "B")
	h.template("a", "A")
	h.must("templates.list", nil, &l)
	if len(l) != 2 || l[0] != "a" || l[1] != "b" {
		t.Fatal(l)
	}
	var rd TemplateResp
	h.must("templates.read", TemplateReq{Name: "a"}, &rd)
	if rd.Text != "A" || rd.Path != filepath.Join(h.cfg, "gote", "templates", "a.md") {
		t.Fatalf("%+v", rd)
	}
	h.must("templates.rename", TemplateRenameReq{Name: "a", New: "c"}, nil)
	h.wantCode("templates.rename", TemplateRenameReq{Name: "c", New: "b"}, "conflict")
	h.wantCode("templates.read", TemplateReq{Name: "a"}, "not_found")
	h.must("templates.delete", TemplateReq{Name: "c"}, nil)
	h.wantCode("templates.delete", TemplateReq{Name: "c"}, "not_found")
	var e TemplateResp
	h.must("templates.ensure", TemplateReq{Name: "fresh"}, &e)
	if _, err := os.Stat(e.Path); err != nil {
		t.Fatal(err)
	}
	h.wantCode("templates.read", TemplateReq{Name: "../x"}, "invalid")
}

func TestExportImportRoundTrip(t *testing.T) {
	h := newHarness(t)
	h.write("a.md", "alpha [[b]]\n")
	h.write("d/b.md", "beta\n")
	h.write(".trash/old.md", "old\n")
	h.template("tpl", "T")
	h.reconcile()
	h.must("pins.add", IDReq{ID: "d/b.md"}, nil)
	arc := filepath.Join(t.TempDir(), "out.tar.gz")
	var ex ExportResp
	h.must("export", ExportReq{Path: arc}, &ex)
	if ex.Files < 4 {
		t.Fatalf("%+v", ex)
	}

	h2 := newHarness(t)
	h2.write("junk.md", "x")
	h2.wantCode("import", ImportReq{Path: arc}, "conflict")
	os.Remove(filepath.Join(h2.dir, "junk.md"))
	h2.must("import", ImportReq{Path: arc}, nil)
	for f, want := range map[string]string{"a.md": "alpha [[b]]\n", "d/b.md": "beta\n", ".trash/old.md": "old\n"} {
		if h2.read(f) != want {
			t.Fatalf("%s: %q", f, h2.read(f))
		}
	}
	b, err := os.ReadFile(filepath.Join(h2.cfg, "gote", "templates", "tpl.md"))
	if err != nil || string(b) != "T" {
		t.Fatalf("template: %q %v", b, err)
	}
	if h2.count("SELECT count(*) FROM notes") != 2 || h2.count("SELECT count(*) FROM pins WHERE note_id='d/b.md'") != 1 {
		t.Fatal("index/pins not restored")
	}
	h2.write("more.md", "x")
	h2.must("import", ImportReq{Path: arc, Force: true}, nil)
}

type arcEntry struct {
	name string
	body string
	typ  byte
	size int64
}

func craftArchive(t *testing.T, es []arcEntry) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "evil.tar.gz")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range es {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		size := int64(len(e.body))
		if e.size > 0 {
			size = e.size
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o644, Size: size}
		if typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if e.size > 0 {
				if _, err := io.CopyN(tw, zeroReader{}, e.size); err != nil {
					t.Fatal(err)
				}
			} else if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	tw.Close()
	gz.Close()
	f.Close()
	return p
}

type zeroReader struct{}

func (zeroReader) Read(b []byte) (int, error) { clear(b); return len(b), nil }

func TestImportRejectsDotSegments(t *testing.T) {
	for _, name := range []string{"notes/.git/config", "notes/.obsidian/x.md", "notes/d/.hidden.md", "templates/.x.md"} {
		h := newHarness(t)
		arc := craftArchive(t, []arcEntry{{name: name, body: "x"}})
		h.wantCode("import", ImportReq{Path: arc}, "invalid")
	}
	h := newHarness(t)
	arc := craftArchive(t, []arcEntry{{name: "notes/.quick.md", body: "q"}, {name: "notes/.trash/a.md", body: "t"}})
	h.must("import", ImportReq{Path: arc}, nil)
	if h.read(".quick.md") != "q" || h.read(".trash/a.md") != "t" {
		t.Fatal("allowed dot paths not restored")
	}
}

func TestImportRefusesSymlinkDestination(t *testing.T) {
	h := newHarness(t)
	victim := filepath.Join(t.TempDir(), "victim.md")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(h.dir, "a.md")); err != nil {
		t.Fatal(err)
	}
	arc := craftArchive(t, []arcEntry{{name: "notes/a.md", body: "pwn"}})
	h.wantCode("import", ImportReq{Path: arc, Force: true}, "invalid")
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("wrote through symlink: %q", b)
	}
}

func TestImportRefusesSymlinkedDir(t *testing.T) {
	h := newHarness(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(h.dir, "d")); err != nil {
		t.Fatal(err)
	}
	arc := craftArchive(t, []arcEntry{{name: "notes/d/a.md", body: "pwn"}})
	h.wantCode("import", ImportReq{Path: arc, Force: true}, "invalid")
	if _, err := os.Stat(filepath.Join(outside, "a.md")); err == nil {
		t.Fatal("wrote through symlinked dir")
	}
}

func TestImportSizeCaps(t *testing.T) {
	old := maxImportFile
	maxImportFile = 1024
	maxImportTotal = 1500
	t.Cleanup(func() { maxImportFile = old; maxImportTotal = 2 << 30 })
	h := newHarness(t)
	h.wantCode("import", ImportReq{Path: craftArchive(t, []arcEntry{{name: "notes/big.md", size: 2048}})}, "invalid")
	h.wantCode("import", ImportReq{Path: craftArchive(t, []arcEntry{
		{name: "notes/a.md", size: 1000}, {name: "notes/b.md", size: 1000}}), Force: true}, "invalid")
	if h.exists("big.md") || h.exists("a.md") {
		t.Fatal("partial write before cap check")
	}
}

func TestImportNoForceKeepsTemplatesAndIgnoresDSStore(t *testing.T) {
	h := newHarness(t)
	h.write(".DS_Store", "junk")
	h.template("tpl", "mine")
	arc := craftArchive(t, []arcEntry{{name: "templates/tpl.md", body: "theirs"}})
	h.wantCode("import", ImportReq{Path: arc}, "conflict")
	b, _ := os.ReadFile(filepath.Join(h.cfg, "gote", "templates", "tpl.md"))
	if string(b) != "mine" {
		t.Fatal("template overwritten")
	}
	os.Remove(filepath.Join(h.cfg, "gote", "templates", "tpl.md"))
	h.must("import", ImportReq{Path: arc}, nil)
}

func TestExportSkipsHiddenAndConfig(t *testing.T) {
	h := newHarness(t)
	h.write("a.md", "a")
	h.write(".git/config", "secret")
	h.write(".obsidian/x.md", "o")
	h.write(".quick.md", "q")
	h.write(".trash/t.md", "t")
	if err := os.MkdirAll(filepath.Join(h.cfg, "gote"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(h.cfg, "gote", "config.yaml"), []byte("semantic:\n  api_key: sk-secret\n"), 0o600)
	arc := filepath.Join(t.TempDir(), "o.tar.gz")
	h.must("export", ExportReq{Path: arc}, nil)
	st, _ := os.Stat(arc)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	f, _ := os.Open(arc)
	defer f.Close()
	gz, _ := gzip.NewReader(f)
	tr := tar.NewReader(gz)
	got := map[string]bool{}
	for {
		hd, err := tr.Next()
		if err != nil {
			break
		}
		got[hd.Name] = true
	}
	for _, bad := range []string{"config.yaml", "notes/.git/config", "notes/.obsidian/x.md"} {
		if got[bad] {
			t.Fatalf("archive contains %s", bad)
		}
	}
	for _, ok := range []string{"notes/a.md", "notes/.quick.md", "notes/.trash/t.md", "pins.json"} {
		if !got[ok] {
			t.Fatalf("archive missing %s: %v", ok, got)
		}
	}
}

func TestNewNoteAndDailyLocationsFollowConfig(t *testing.T) {
	h := newHarness(t)
	h.env.Cfg.NewNoteDir, h.env.Cfg.DailyNote = "Notes", "Notes/{date}"
	for name, want := range map[string]string{"idea": "Notes/idea.md", "projects/x": "projects/x.md"} {
		var r CreateResp
		h.must("notes.create", CreateReq{Name: name}, &r)
		if r.ID != want || !h.exists(want) {
			t.Errorf("%s created as %s, want %s", name, r.ID, want)
		}
	}
	var r CreateResp
	h.must("notes.create", CreateReq{Name: "dated", Prefix: "date"}, &r)
	if r.ID != "Notes/260305_dated.md" {
		t.Error(r.ID)
	}
	h.write(".quick.md", "text\n")
	h.must("quick.save", QuickSaveReq{Name: "saved"}, &r)
	if r.ID != "Notes/saved.md" {
		t.Error(r.ID)
	}
	h.write("Notes/260305.md", "written by another app\n")
	h.must("daily.open", DailyReq{}, &r)
	if r.ID != "Notes/260305.md" || r.Created || h.read(r.ID) != "written by another app\n" {
		t.Errorf("existing daily note not used: %+v", r)
	}
}
