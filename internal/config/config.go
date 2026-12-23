package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/banorton/gote/internal/dates"
	"github.com/banorton/gote/internal/paths"
)

type Config struct {
	NotesDir string `yaml:"notes_dir"`
	Editor   string `yaml:"editor"`
	Server   bool   `yaml:"server"`
	// NewNoteDir is where a new note named without a folder goes; empty is the top
	// of NotesDir.
	NewNoteDir string `yaml:"new_note_dir"`
	// DailyNote is the daily note's path without .md; {date} becomes yymmdd.
	DailyNote  string `yaml:"daily_note"`
	DiagramDir string `yaml:"diagram_dir"`
	DiagramPNG string `yaml:"diagram_png"`
	// DateFormat is how created:/modified: filter values are written: iso or compact.
	DateFormat string   `yaml:"date_format"`
	Semantic   Semantic `yaml:"semantic"`
	Sync       Sync     `yaml:"sync"`

	// Fingerprint identifies the config file bytes this value was loaded from.
	Fingerprint string `yaml:"-" json:"-"`
}

type Semantic struct {
	Provider     string   `yaml:"provider"`
	BaseURL      string   `yaml:"base_url"`
	Model        string   `yaml:"model"`
	Dimensions   int      `yaml:"dimensions"`
	APIKey       string   `yaml:"api_key"`
	APIKeyEnv    string   `yaml:"api_key_env"`
	APIKeyCmd    string   `yaml:"api_key_cmd"`
	EmbedCmd     string   `yaml:"embed_cmd"`
	BatchSize    int      `yaml:"batch_size"`
	ExcludeTags  []string `yaml:"exclude_tags"`
	PricePerMTok float64  `yaml:"price_per_mtok"`
}

// Sync is the opt-in git commit-and-push of notes_dir by the server.
type Sync struct {
	Enabled     bool          `yaml:"enabled"`
	CommitAfter time.Duration `yaml:"commit_after"`
	Message     string        `yaml:"message"`
}

func (s *Sync) validate() error {
	if !s.Enabled {
		if s.CommitAfter != 0 || s.Message != "" {
			return fmt.Errorf("sync.enabled: commit_after and message need enabled: true")
		}
		return nil
	}
	if _, err := exec.LookPath("git"); err != nil {
		return fmt.Errorf("sync.enabled: git not found on PATH")
	}
	if s.CommitAfter == 0 {
		s.CommitAfter = 2 * time.Minute
	}
	if s.CommitAfter < time.Second {
		return fmt.Errorf("sync.commit_after: must be at least 1s, got %s", s.CommitAfter)
	}
	if s.Message == "" {
		s.Message = "gote: sync {host} {time}"
	}
	return nil
}

// Values of the diagram_png key.
const (
	PNGCache   = "cache"
	PNGSidecar = "sidecar"
	PNGOff     = "off"
)

const (
	ProviderOpenAI  = "openai"
	ProviderCommand = "command"
)

func (s Semantic) isZero() bool {
	return s.Provider == "" && s.BaseURL == "" && s.Model == "" && s.Dimensions == 0 && s.APIKey == "" &&
		s.APIKeyEnv == "" && s.APIKeyCmd == "" && s.EmbedCmd == "" && s.BatchSize == 0 &&
		len(s.ExcludeTags) == 0 && s.PricePerMTok == 0
}

// Enabled reports whether semantic search is configured; an absent or empty block is disabled.
func (s Semantic) Enabled() bool { return s.Provider != "" }

func (s *Semantic) validate() error {
	if s.isZero() {
		return nil
	}
	if s.BatchSize < 0 {
		return fmt.Errorf("semantic.batch_size: must be >= 0, got %d", s.BatchSize)
	}
	if s.Dimensions < 0 {
		return fmt.Errorf("semantic.dimensions: must be >= 0, got %d", s.Dimensions)
	}
	if s.PricePerMTok < 0 {
		return fmt.Errorf("semantic.price_per_mtok: must be >= 0")
	}
	if s.BatchSize == 0 {
		s.BatchSize = 64
	}
	switch s.Provider {
	case ProviderOpenAI:
		if s.EmbedCmd != "" {
			return fmt.Errorf("semantic.embed_cmd: only valid with provider command")
		}
		n := 0
		for _, v := range []string{s.APIKey, s.APIKeyEnv, s.APIKeyCmd} {
			if v != "" {
				n++
			}
		}
		if n != 1 {
			return fmt.Errorf("semantic.api_key: exactly one of api_key, api_key_env, api_key_cmd is required for provider openai, got %d", n)
		}
		if s.BaseURL == "" {
			s.BaseURL = "https://api.openai.com/v1"
		}
		if s.Model == "" {
			s.Model = "text-embedding-3-small"
		}
	case ProviderCommand:
		if s.APIKey != "" || s.APIKeyEnv != "" || s.APIKeyCmd != "" {
			return fmt.Errorf("semantic.api_key: api key options are only valid with provider openai")
		}
		if s.EmbedCmd == "" {
			return fmt.Errorf("semantic.embed_cmd: required for provider command")
		}
		if s.Model == "" {
			return fmt.Errorf("semantic.model: required for provider command")
		}
	case "":
		return fmt.Errorf("semantic.provider: required (openai or command)")
	default:
		return fmt.Errorf("semantic.provider: must be openai or command, got %q", s.Provider)
	}
	return nil
}

// KeyFileWarning returns a one-line warning when an inline api_key sits in a
// config file with any group or other permission bit set; empty otherwise.
func (c *Config) KeyFileWarning() string {
	if c.Semantic.APIKey == "" {
		return ""
	}
	p := Path()
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm()&0o077 == 0 {
		return ""
	}
	return fmt.Sprintf("gote: warning: %s contains api_key and has group or other permission bits (mode %o); run chmod 600", p, st.Mode().Perm())
}

// DailyDate is the placeholder daily_note must contain.
const DailyDate = "{date}"

func validDailyNote(d string) error {
	if err := validDir(d); err != nil {
		return err
	}
	if !strings.Contains(path.Base(d), DailyDate) {
		return fmt.Errorf("the filename must contain %s, got %q", DailyDate, d)
	}
	return nil
}

// validDir requires a relative, local path with no dot segments.
func validDir(d string) error {
	if d == "" || filepath.IsAbs(d) || !filepath.IsLocal(d) {
		return fmt.Errorf("must be a relative path inside notes_dir, got %q", d)
	}
	for _, seg := range strings.Split(filepath.ToSlash(d), "/") {
		if strings.HasPrefix(seg, ".") {
			return fmt.Errorf("must not contain dot segments, got %q", d)
		}
	}
	return nil
}

func Path() string { return filepath.Join(paths.ConfigDir(), "config.yaml") }

func Load() (*Config, error) {
	p := Path()
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("config file %s not found: create it with at least `notes_dir: ~/notes`", p)
		}
		return nil, fmt.Errorf("read config %s: %w", p, err)
	}
	sum := sha256.Sum256(data)
	c := Config{Fingerprint: hex.EncodeToString(sum[:8]), Server: true, DailyNote: "daily/" + DailyDate + "_daily", DiagramDir: "diagrams", DiagramPNG: PNGCache, DateFormat: dates.ISO}
	if err := yaml.UnmarshalWithOptions(data, &c, yaml.Strict()); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", p, err)
	}
	if c.NotesDir == "" {
		return nil, fmt.Errorf("config %s: missing required key notes_dir", p)
	}
	if c.NotesDir == "~" || strings.HasPrefix(c.NotesDir, "~/") {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("config %s: expand ~ in notes_dir: %w", p, err)
		}
		c.NotesDir = filepath.Join(h, strings.TrimPrefix(c.NotesDir, "~"))
	}
	if !filepath.IsAbs(c.NotesDir) {
		return nil, fmt.Errorf("config %s: notes_dir: must be an absolute path or start with ~, got %q", p, c.NotesDir)
	}
	if err := validDir(c.DiagramDir); err != nil {
		return nil, fmt.Errorf("config %s: diagram_dir: %w", p, err)
	}
	if c.NewNoteDir != "" {
		if err := validDir(c.NewNoteDir); err != nil {
			return nil, fmt.Errorf("config %s: new_note_dir: %w", p, err)
		}
		c.NewNoteDir = path.Clean(filepath.ToSlash(c.NewNoteDir))
	}
	c.DailyNote = strings.TrimSuffix(c.DailyNote, ".md")
	if err := validDailyNote(c.DailyNote); err != nil {
		return nil, fmt.Errorf("config %s: daily_note: %w", p, err)
	}
	c.DailyNote = path.Clean(c.DailyNote)
	switch c.DiagramPNG {
	case PNGCache, PNGSidecar, PNGOff:
	default:
		return nil, fmt.Errorf("config %s: diagram_png: must be cache, sidecar or off, got %q", p, c.DiagramPNG)
	}
	if c.DateFormat != dates.ISO && c.DateFormat != dates.Compact {
		return nil, fmt.Errorf("config %s: date_format: must be iso or compact, got %q", p, c.DateFormat)
	}
	if err := c.Semantic.validate(); err != nil {
		return nil, fmt.Errorf("config %s: %w", p, err)
	}
	if err := c.Sync.validate(); err != nil {
		return nil, fmt.Errorf("config %s: %w", p, err)
	}
	st, err := os.Stat(c.NotesDir)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("config %s: notes_dir %s does not exist or is not a directory", p, c.NotesDir)
	}
	if c.Editor == "" {
		c.Editor = os.Getenv("EDITOR")
	}
	if c.Editor == "" {
		c.Editor = "vi"
	}
	return &c, nil
}
