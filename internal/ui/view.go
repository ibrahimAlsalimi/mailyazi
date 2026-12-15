package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mailyazi/internal/config"
	"mailyazi/internal/mail"
	"mailyazi/internal/textsafe"
)

type styles struct {
	plain, accent, cursor, inactive, unread, star, attachment, selected, dim, err, success lipgloss.Style
}

func newStyles(c config.Colors) styles {
	fg := func(v string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(v)) }
	return styles{plain: lipgloss.NewStyle(), accent: fg(c.Accent).Bold(true),
		cursor:   fg(c.CursorFg).Background(lipgloss.Color(c.CursorBg)),
		inactive: fg(c.InactiveFg).Background(lipgloss.Color(c.InactiveBg)),
		unread:   fg(c.Unread), star: fg(c.Star), attachment: fg(c.Attachment), selected: fg(c.Selected),
		dim: fg(c.Dim), err: fg(c.Error).Bold(true), success: fg(c.Success)}
}

const minWidth, minHeight = 16, 6

// layout holds the column widths; 0 means hidden.
type layout struct{ folders, list, preview int }

// layout hides the preview first, then the folders. The focused column is
// always visible, so every column can still be reached with h and l.
func (m *Model) layout() layout {
	w := m.width
	switch {
	case w >= 100:
		f := clamp(w*17/100, 16, 28)
		list := (w - f - 2) * 52 / 100
		return layout{f, list, w - f - 2 - list}
	case w >= 64 && m.focus == colPreview:
		list := w * 40 / 100
		return layout{0, list, w - 1 - list}
	case w >= 64:
		return layout{18, w - 19, 0}
	case m.focus == colFolders:
		return layout{folders: w}
	case m.focus == colPreview:
		return layout{preview: w}
	}
	return layout{list: w}
}

// bodyHeight leaves a line for the title and one for the status bar.
func (m *Model) bodyHeight() int { return max(m.height-2, 1) }

func (m *Model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.WindowTitle = "mailyazi"
	if m.mode != modeSearch && m.mode != modePicker {
		// Lets shortcuts work on an Arabic keyboard layout: see action().
		v.KeyboardEnhancements.ReportAlternateKeys = true
		v.KeyboardEnhancements.ReportAllKeysAsEscapeCodes = true
		v.KeyboardEnhancements.ReportAssociatedText = true
	}
	if m.width < minWidth || m.height < minHeight {
		v.SetContent(textsafe.Cut("too small", m.width))
		return v
	}
	body := m.columns()
	if full := m.fullScreen(); full != nil {
		body = full
	}
	screen := strings.Join(append(append([]string{m.titleLine()}, body...), m.statusLine()), "\n")
	if box := m.dialog(); box != "" {
		x, y := max((m.width-lipgloss.Width(box))/2, 0), max((m.height-lipgloss.Height(box))/2, 0)
		screen = lipgloss.NewCompositor(lipgloss.NewLayer(screen), lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render()
	}
	v.SetContent(screen)
	return v
}

func (m *Model) titleLine() string {
	title := "mailyazi"
	if m.cur != nil {
		title = m.cur.folder.Name
		if m.cur.query != "" {
			title += "  search: " + m.cur.query
		}
	}
	return m.styles.accent.Render(textsafe.Cell(" "+title, m.width))
}

func (m *Model) columns() []string {
	l, h := m.layout(), m.bodyHeight()
	var cols [][]string
	if l.folders > 0 {
		cols = append(cols, m.folderLines(l.folders, h))
	}
	if l.list > 0 {
		cols = append(cols, m.emailLines(l.list, h))
	}
	if l.preview > 0 {
		cols = append(cols, m.previewColumn(l.preview, h))
	}
	border := m.styles.dim.Render("│")
	out := make([]string, h)
	for i := range out {
		row := make([]string, len(cols))
		for j := range cols {
			row[j] = cols[j][i]
		}
		out[i] = strings.Join(row, border)
	}
	return out
}

// fill pads a column with empty lines to exactly h.
func fill(lines []string, w, h int) []string {
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return lines[:h]
}

func (m *Model) rowStyle(isCursor bool, col column) lipgloss.Style {
	switch {
	case !isCursor:
		return m.styles.plain
	case m.focus == col:
		return m.styles.cursor
	}
	return m.styles.inactive
}

func (m *Model) folderLines(w, h int) []string {
	var out []string
	for i := m.folderTop; i < len(m.folders) && len(out) < h; i++ {
		f := m.folders[i]
		count := ""
		if f.Unread != nil && *f.Unread > 0 {
			count = fmt.Sprintf(" %d ", *f.Unread)
		}
		style := m.rowStyle(i == m.folderCur, colFolders)
		if m.cur != nil && f.ID == m.cur.folder.ID {
			style = style.Bold(true)
		}
		out = append(out, style.Render(textsafe.Cell(" "+f.Name, w-len(count))+count))
	}
	return fill(out, w, h)
}

func (m *Model) emailLines(w, h int) []string {
	l := m.cur
	if l == nil || len(l.items) == 0 {
		text := "No emails"
		switch {
		case m.foldersLoading || l != nil && l.loading:
			text = "Loading…"
		case l == nil || l.loaded.IsZero():
			text = ""
		case l.query != "":
			text = "Nothing found"
		}
		return fill([]string{m.styles.dim.Render(textsafe.Cell(" "+text, w))}, w, h)
	}
	var out []string
	for i := l.top; i < len(l.items) && len(out) < h; i++ {
		out = append(out, m.emailLine(l, i, w))
	}
	return fill(out, w, h)
}

// emailLine draws: marks, sender, subject, attachment mark, date.
func (m *Model) emailLine(l *list, i, w int) string {
	e := l.items[i]
	isCursor := i == l.cursor
	base := m.rowStyle(isCursor, colList)
	if !e.Seen {
		base = base.Bold(true)
	}
	// On the cursor row the marks take its color, to stay readable.
	mark := func(on bool, sign string, s lipgloss.Style) string {
		if !on {
			return base.Render(strings.Repeat(" ", textsafe.Width(sign)))
		}
		if isCursor {
			return base.Render(sign)
		}
		return base.Foreground(s.GetForeground()).Render(sign)
	}
	date := shortDate(e.Date, m.now())
	sender := "(unknown)"
	people := e.From
	if l.folder.Role == "sent" || l.folder.Role == "drafts" {
		people = e.To
	}
	if len(people) > 0 {
		sender = people[0].Display()
	}
	subject := e.Subject
	if subject == "" {
		subject = "(no subject)"
	}
	marks := mark(l.selected[e.ID], "┃", m.styles.selected) + mark(!e.Seen, "●", m.styles.unread) + mark(e.Flagged, "★", m.styles.star)
	rest := w - 3 - 2 - textsafe.Width(date) - 3 // marks, attachment, spaces
	senderW := clamp(rest*35/100, 8, 26)
	subjectW := rest - senderW
	if subjectW < 4 { // very narrow: the subject alone
		return marks + base.Render(textsafe.Cell(subject, w-3))
	}
	when := base.Render(" " + date + " ")
	if !isCursor {
		when = m.styles.dim.Render(" " + date + " ")
	}
	return marks + base.Render(textsafe.Cell(sender, senderW)+" "+textsafe.Cell(subject, subjectW)) +
		mark(e.HasAttachment, "📎", m.styles.attachment) + when
}

// shortDate always takes 8 cells. The preview shows the full date.
func shortDate(t, now time.Time) string {
	text := ""
	if !t.IsZero() {
		t, now = t.Local(), now.Local()
		switch {
		case t.Year() == now.Year() && t.YearDay() == now.YearDay():
			text = t.Format("15:04")
		case t.Year() == now.Year():
			text = t.Format("2 Jan")
		default:
			text = t.Format("Jan 2006")
		}
	}
	return fmt.Sprintf("%8s", text)
}

func (m *Model) previewColumn(w, h int) []string {
	p := &m.preview
	var out []string
	switch {
	case p.err != nil:
		for _, line := range textsafe.Wrap(p.err.Error(), w-2) {
			out = append(out, m.styles.err.Render(textsafe.Cell(" "+line, w)))
		}
	case p.lines == nil && p.loading:
		out = append(out, m.styles.dim.Render(textsafe.Cell(" Loading…", w)))
	default:
		for i := p.scroll; i < len(p.lines) && len(out) < h; i++ {
			out = append(out, m.headerStyle(p.lines, i).Render(textsafe.Cell(" "+p.lines[i], w)))
		}
	}
	return fill(out, w, h)
}

// headerStyle dims the header block, which ends at the first empty line.
func (m *Model) headerStyle(lines []string, i int) lipgloss.Style {
	for j := 0; j <= i; j++ {
		if lines[j] == "" {
			return m.styles.plain
		}
	}
	if i == 0 {
		return m.styles.accent
	}
	return m.styles.dim
}

func (m *Model) statusLine() string {
	if line := m.promptLine(); line != "" {
		return line
	}
	left := " "
	if l := m.cur; l != nil {
		position := 0
		if len(l.items) > 0 {
			position = l.cursor + 1
		}
		more := ""
		if l.next != "" {
			more = "+"
		}
		left += fmt.Sprintf("%s  %d/%d%s", l.folder.Name, position, len(l.items), more)
		if n := len(l.selected); n > 0 {
			left += fmt.Sprintf("  %d selected", n)
		}
	}
	style, right := m.styles.success, m.message
	if m.isError {
		style = m.styles.err
	}
	if busy := m.activity(); busy != "" && !m.isError {
		style, right = m.styles.dim, m.spin.View()+" "+busy
	} else if right == "" {
		style, right = m.styles.dim, m.keyName("help")+" help"
	}
	left = textsafe.Cut(left, m.width/2)
	room := m.width - textsafe.Width(left) - 3
	right = textsafe.Cut(right, room)
	gap := m.width - textsafe.Width(left) - textsafe.Width(right) - 2
	return m.styles.accent.Render(" "+left) + strings.Repeat(" ", max(gap, 0)) + style.Render(right) + " "
}

// activity names the work in progress, "" when idle.
func (m *Model) activity() string {
	switch {
	case m.running:
		return m.jobs[0].label
	case m.mode == modeOpening:
		return "Opening…"
	case m.foldersLoading:
		return "Loading folders…"
	case m.cur != nil && m.cur.loading:
		return "Loading emails…"
	case m.preview.loading && m.preview.cancel != nil:
		return "Loading preview…"
	}
	return ""
}

func senderOf(e mail.Envelope) string {
	if len(e.From) == 0 {
		return "unknown sender"
	}
	return e.From[0].Display()
}
