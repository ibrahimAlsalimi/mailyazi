package textsafe

import (
	"strings"
	"testing"
	"unicode"
)

func TestLineRemovesControlSequences(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[31mred\x1b[0m":                   "red",
		"\x1b]0;title\x07after":                "after",
		"\x1b]8;;http://x\x1b\\link\x1b]8;;\a": "link",
		"a\u009b31mb":                          "ab",
		"one\r\ntwo\tthree":                    "one two three",
		"bell\a nul\x00":                       "bell nul",
		"photo‮gpj.exe":                        "photogpj.exe",
		"bad \xff utf8":                        "bad � utf8",
		"\x1b]0;unfinished":                    "]0;unfinished",
		"مرحبا hello":                          "مرحبا hello",
		"می‌خواهم":                             "می‌خواهم",
	} {
		if got := Line(in); got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBlockKeepsTextAfterUnfinishedSequence(t *testing.T) {
	got := Block("a\x1b]0;oops\nsecond line\x1b_x")
	if !strings.Contains(got, "second line") {
		t.Fatalf("lost text: %q", got)
	}
}

func FuzzNoControls(f *testing.F) {
	f.Add("\x1b[31m\u009d x")
	f.Add("\x1b\x1b[[mm")
	f.Fuzz(func(t *testing.T, s string) {
		for _, r := range Block(s) {
			if r != '\n' && (unicode.IsControl(r) || hidden(r)) {
				t.Fatalf("%q left %U", s, r)
			}
		}
		if w := Width(Cell(s, 12)); w != 12 {
			t.Fatalf("Cell(%q) is %d wide", s, w)
		}
	})
}

func TestArabicCut(t *testing.T) {
	s := "اجتماع الفريق meeting tomorrow"
	if Width("السَّلام") != 6 { // marks above letters take no cell
		t.Errorf("width with marks = %d", Width("السَّلام"))
	}
	got := Cut(s, 10)
	if Width(got) != 10 || !strings.HasPrefix(s, strings.TrimSuffix(got, "…")) {
		t.Errorf("Cut = %q (%d cells): must be a prefix in logical order", got, Width(got))
	}
}
