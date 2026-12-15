package config

import (
	"strings"
	"testing"
)

func TestDefaultsAndOverrides(t *testing.T) {
	c, err := Parse("page_size = 20\n[keys]\nquit = [\"Q\"]\n[colors]\nerror = \"#ff0000\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.PageSize != 20 || c.Keys["quit"][0] != "Q" || c.Keys["up"][0] != "k" || c.Colors.Error != "#ff0000" || c.Colors.Accent == "" ||
		c.Viewers[0][0] != "hglow" || c.PreviewDelay.Milliseconds() != 150 {
		t.Fatalf("%+v", c)
	}
}

func TestMistakesAreReported(t *testing.T) {
	for text, want := range map[string]string{
		"pagesize = 3":               "unknown setting",
		"[keys]\nfly = [\"f\"]":      "unknown action",
		"[keys]\nquit = [\"j\"]":     "used for both",
		"[colors]\nerror = \"redd\"": "bad color",
		"page_size = 0":              "page_size",
		"downloads = \"here\"":       "downloads",
		"viewers = [[]]":             "empty",
		"x = ":                       "toml",
	} {
		if _, err := Parse(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", text, err, want)
		}
	}
}
