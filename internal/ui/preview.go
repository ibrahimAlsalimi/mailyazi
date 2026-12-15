package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mailyazi/internal/mail"
	"mailyazi/internal/textsafe"
	"mailyazi/internal/viewer"
)

const (
	cachedPreviews  = 100
	maxPreviewBytes = 1 << 20 // longer bodies are cut, in the preview only
)

type preview struct {
	key    string // folder and ID of the email it shows
	width  int
	lines  []string
	scroll int
	err    error

	seq     int
	cancel  context.CancelFunc
	loading bool

	cache map[string]mail.Message // in memory only
	order []string                // oldest first
}

type previewTickMsg struct{ seq int }

type previewMsg struct {
	seq   int
	msg   mail.Message
	lines []string
	err   error
}

// syncPreview runs after every update. When the selected email or the width
// changed, it cancels the old preview and starts a short wait for the new one,
// so that holding j down loads nothing.
func (m *Model) syncPreview() tea.Cmd {
	p := &m.preview
	key, width := "", m.layout().preview-2
	if e := m.cur.current(); e != nil && width > 0 {
		key = listKey(m.cur.folder.ID, e.ID)
	}
	if key == p.key && (width == p.width || key == "") {
		return nil
	}
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	if key != p.key {
		p.lines, p.scroll = nil, 0
	}
	p.key, p.width, p.err = key, width, nil
	p.seq++
	p.loading = key != ""
	if key == "" {
		return nil
	}
	seq := p.seq
	return m.after(m.cfg.PreviewDelay, func(time.Time) tea.Msg { return previewTickMsg{seq} })
}

func (m *Model) onPreviewTick(msg previewTickMsg) tea.Cmd {
	p := &m.preview
	e := m.cur.current()
	if msg.seq != p.seq || e == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	folder, id, width := m.cur.folder.ID, e.ID, p.width
	cached, ok := p.cache[p.key]
	return func() tea.Msg {
		defer cancel()
		full := cached
		if !ok {
			var err error
			if full, err = m.client.Read(ctx, folder, id, false); err != nil {
				return previewMsg{seq: msg.seq, err: err}
			}
		}
		return previewMsg{seq: msg.seq, msg: full, lines: m.previewLines(ctx, full, width)}
	}
}

func (m *Model) onPreview(msg previewMsg) tea.Cmd {
	p := &m.preview
	if msg.seq != p.seq {
		return nil
	}
	p.loading, p.err, p.lines = false, msg.err, msg.lines
	p.scroll = clamp(p.scroll, 0, len(p.lines)-m.bodyHeight())
	if msg.err != nil {
		if mail.IsKind(msg.err, mail.Auth) {
			m.fail(msg.err)
		}
		return nil
	}
	m.remember(p.key, msg.msg)
	return nil
}

func (m *Model) remember(key string, msg mail.Message) {
	p := &m.preview
	if p.cache == nil {
		p.cache = map[string]mail.Message{}
	}
	if _, ok := p.cache[key]; !ok {
		p.order = append(p.order, key)
	}
	p.cache[key] = msg
	for len(p.order) > cachedPreviews {
		delete(p.cache, p.order[0])
		p.order = slices.Delete(p.order, 0, 1)
	}
}

// previewLines runs in the background, so it must not touch changing fields.
func (m *Model) previewLines(ctx context.Context, msg mail.Message, width int) []string {
	lines := headerLines(msg, width, false)
	body := textsafe.Wrap(plainText(ctx, msg, m.cfg.Previewers, width, maxPreviewBytes), width)
	if body == nil {
		body = []string{"(no text)"}
	}
	return append(append(lines, ""), body...)
}

// headerLines shows one line per header, cut to the width, or whole if wrap.
func headerLines(msg mail.Message, width int, wrap bool) []string {
	var out []string
	add := func(name, value string) {
		switch {
		case value == "":
		case wrap:
			out = append(out, textsafe.Wrap(textsafe.Line(name+": "+value), width)...)
		default:
			out = append(out, textsafe.Cut(name+": "+value, width))
		}
	}
	add("Subject", msg.Subject)
	add("From", mail.JoinAddresses(msg.From))
	add("To", mail.JoinAddresses(msg.To))
	add("Cc", mail.JoinAddresses(msg.Cc))
	if !msg.Date.IsZero() {
		add("Date", msg.Date.Local().Format("Mon 2 Jan 2006, 15:04"))
	}
	for _, a := range msg.Attachments {
		add("File", fmt.Sprintf("%s (%s)", a.Filename, size(a.Size)))
	}
	return out
}

// plainText prefers the text part, which is always the safest one.
func plainText(ctx context.Context, msg mail.Message, previewers [][]string, width, limit int) string {
	text := ""
	if msg.Text != nil {
		text = *msg.Text
	}
	if strings.TrimSpace(text) == "" && msg.HTML != nil {
		text = viewer.ToText(ctx, previewers, *msg.HTML, width)
	}
	if len(text) > limit {
		text = text[:limit] + "\n(cut here: the email is very long)"
	}
	return text
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
