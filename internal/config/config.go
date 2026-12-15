// Package config reads ~/.config/mailyazi/config.toml on top of the defaults.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Default is the default file, comments included (mailyazi -print-config).
//
//go:embed default.toml
var Default string

type Colors struct {
	Accent, Unread, Star, Attachment, Selected, Dim, Error, Success string

	CursorBg   string `toml:"cursor_bg"`
	CursorFg   string `toml:"cursor_fg"`
	InactiveBg string `toml:"inactive_bg"`
	InactiveFg string `toml:"inactive_fg"`
}

func (c Colors) all() []string {
	return []string{c.Accent, c.Unread, c.Star, c.Attachment, c.Selected, c.Dim, c.Error, c.Success,
		c.CursorBg, c.CursorFg, c.InactiveBg, c.InactiveFg}
}

type Config struct {
	Viewers         [][]string
	Previewers      [][]string
	Downloads       string
	PageSize        int           `toml:"page_size"`
	PreviewDelay    time.Duration `toml:"preview_delay"`
	AttachmentMarks bool          `toml:"attachment_marks"`
	Trash           string
	Himalaya        struct {
		Command, Config, Account string
		Timeout                  time.Duration
		SendTimeout              time.Duration `toml:"send_timeout"`
	}
	Keys   map[string][]string
	Colors Colors
}

// Path is where the user's file lives.
func Path() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = Expand("~/.config")
	}
	return filepath.Join(base, "mailyazi", "config.toml")
}

// Expand replaces a leading "~/".
func Expand(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

// Load returns the defaults when the file does not exist.
func Load(path string) (Config, error) {
	text, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, err
	}
	c, err := Parse(string(text))
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

var color = regexp.MustCompile(`^(#[0-9a-fA-F]{6}|[0-9]{1,2}|1[0-9][0-9]|2[0-4][0-9]|25[0-5])$`)

func Parse(text string) (Config, error) {
	var c Config
	if _, err := toml.Decode(Default, &c); err != nil {
		return c, fmt.Errorf("built-in defaults: %w", err)
	}
	known := map[string]bool{}
	for action := range c.Keys {
		known[action] = true
	}
	// Decoding again into the same value only replaces what the file sets.
	meta, err := toml.Decode(text, &c)
	if err != nil {
		return c, err
	}
	if extra := meta.Undecoded(); len(extra) > 0 {
		return c, fmt.Errorf("unknown setting %q", extra[0].String())
	}
	owner := map[string]string{}
	actions := make([]string, 0, len(c.Keys))
	for action := range c.Keys {
		actions = append(actions, action)
	}
	sort.Strings(actions)
	for _, action := range actions {
		if !known[action] {
			return c, fmt.Errorf("unknown action %q in [keys]", action)
		}
		for _, key := range c.Keys[action] {
			if other, used := owner[key]; used && other != action {
				return c, fmt.Errorf("key %q is used for both %q and %q", key, other, action)
			}
			owner[key] = action
		}
	}
	for _, v := range c.Colors.all() {
		if !color.MatchString(v) {
			return c, fmt.Errorf("bad color %q: use 0 to 255 or #rrggbb", v)
		}
	}
	for _, list := range [][][]string{c.Viewers, c.Previewers} {
		if slices.ContainsFunc(list, func(v []string) bool { return len(v) == 0 }) {
			return c, errors.New("a viewer command is empty")
		}
	}
	if c.PageSize < 1 || c.PageSize > 500 {
		return c, errors.New("page_size must be between 1 and 500")
	}
	c.Downloads = Expand(c.Downloads)
	if !filepath.IsAbs(c.Downloads) {
		return c, errors.New("downloads must be an absolute path or start with ~/")
	}
	c.Himalaya.Config = Expand(c.Himalaya.Config)
	return c, nil
}
