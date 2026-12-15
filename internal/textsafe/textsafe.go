// Package textsafe makes untrusted text safe to print in a terminal, and
// measures it in terminal cells. Text always stays in logical order: the
// terminal decides how to draw Arabic.
package textsafe

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Complete escape sequences are removed whole. String sequences (OSC, DCS...)
// must end on the same line, so an unfinished one cannot hide the rest of an
// email. Whatever is left over loses its control characters in clean().
var escapes = regexp.MustCompile(
	"(?:\x1b\\[|\u009b)[0-?]*[ -/]*[@-~]" + // CSI
		"|(?:\x1b[\\]PX^_]|[\u009d\u0090\u0098\u009e\u009f])[^\x07\x1b\u009c\r\n]*(?:\x07|\x1b\\\\|\u009c)" + // OSC, DCS, ...
		"|\x1b[ -/]+[0-~]")

// hidden reports characters that are invisible and can be used to disguise
// text. ZWNJ, ZWJ and the LRM/RLM/ALM marks stay: Arabic and emoji need them.
func hidden(r rune) bool {
	switch {
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069: // bidi overrides, isolates
		return true
	case r == 0x200B, r == 0x2060, r == 0xFEFF, r == 0x00AD: // zero-width space and friends
		return true
	case r >= 0xFFF9 && r <= 0xFFFB, r >= 0xE0000 && r <= 0xE007F: // annotations, tags
		return true
	case r == 0x10EEEE: // Kitty image placeholder
		return true
	}
	return false
}

func clean(s string, keepLines bool) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = escapes.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 || r == 0x85:
			if keepLines {
				return '\n'
			}
			return ' '
		case r == '\t':
			if keepLines {
				return r
			}
			return ' '
		case unicode.IsControl(r), hidden(r):
			return -1
		}
		return r
	}, s)
}

// Line cleans a one-line value: subject, name, file name, error.
func Line(s string) string { return strings.TrimSpace(clean(s, false)) }

// Block cleans a body, keeping its lines. Tabs become spaces so that widths
// stay predictable.
func Block(s string) string {
	return strings.ReplaceAll(clean(s, true), "\t", "    ")
}

// Width is the number of terminal cells s takes.
func Width(s string) int { return ansi.StringWidth(s) }

// Cut cleans s and shortens it to at most w cells, ending in "…" if cut. It
// keeps leading spaces: they are margins and indentation.
func Cut(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(clean(s, false), w, "…")
}

// Cell is Cut padded with spaces to exactly w cells.
func Cell(s string, w int) string {
	s = Cut(s, w)
	// Measured again after padding: a few characters, such as the Arabic end
	// of ayah sign, join with the space that follows them.
	for n := w - Width(s); n > 0; n = w - Width(s) {
		s += strings.Repeat(" ", n)
	}
	return s
}

// Wrap cleans a body and folds it to w cells, at spaces when possible.
func Wrap(s string, w int) []string {
	s = strings.TrimRight(Block(s), " \n")
	if s == "" {
		return nil
	}
	return strings.Split(ansi.Wrap(s, max(w, 1), ""), "\n")
}
