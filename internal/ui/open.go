package ui

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mailyazi/internal/mail"
	"mailyazi/internal/textsafe"
	"mailyazi/internal/viewer"
)

const maxPagerBytes = 8 << 20

type opening struct {
	seq    int
	cancel context.CancelFunc
}

type openMsg struct {
	seq        int
	folder, id string
	msg        mail.Message
	err        error
}

// openEmail reads the selected email again, this time marking it as read.
func (m *Model) openEmail() tea.Cmd {
	e := m.cur.current()
	if e == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.opening.seq++
	m.opening.cancel = cancel
	m.mode = modeOpening
	seq, folder, id := m.opening.seq, m.cur.folder.ID, e.ID
	return func() tea.Msg {
		defer cancel()
		msg, err := m.client.Read(ctx, folder, id, true)
		return openMsg{seq, folder, id, msg, err}
	}
}

func (m *Model) onOpen(msg openMsg) tea.Cmd {
	if msg.err == nil { // true even if the user stopped waiting
		m.change(msg.folder, []string{msg.id}, func(e *mail.Envelope) { e.Seen = true })
		m.remember(listKey(msg.folder, msg.id), msg.msg)
	}
	if msg.seq != m.opening.seq || m.mode != modeOpening {
		return nil
	}
	m.mode = modeBrowse
	if msg.err != nil {
		m.fail(msg.err)
		return nil
	}
	html := msg.msg.HTML
	if html == nil || strings.TrimSpace(*html) == "" {
		return m.openPager(msg.msg)
	}
	argv := viewer.Pick(m.cfg.Viewers)
	if argv == nil {
		return m.openPager(msg.msg)
	}
	path, err := viewer.WriteTemp(*html)
	if err != nil {
		m.fail(fmt.Errorf("cannot write the temporary file: %w", err))
		return m.openPager(msg.msg)
	}
	// tea.ExecProcess gives the terminal to the viewer and takes it back after.
	return m.exec(viewer.Command(argv, path), func(err error) tea.Msg {
		os.Remove(path)
		return viewerDoneMsg{argv[0], msg.msg, err}
	})
}

type viewerDoneMsg struct {
	name string
	msg  mail.Message
	err  error
}

func (m *Model) onViewerDone(msg viewerDoneMsg) tea.Cmd {
	if msg.err == nil {
		return nil // the model did not change: same folder, same position
	}
	m.fail(fmt.Errorf("%s failed: %w", msg.name, msg.err))
	return m.openPager(msg.msg)
}

// pager is the built-in scrollable view.
type pager struct {
	msg    mail.Message
	text   string
	lines  []string
	scroll int
}

type pagerMsg struct {
	msg  mail.Message
	text string
}

func (m *Model) openPager(msg mail.Message) tea.Cmd {
	width := m.width - 2
	return func() tea.Msg { // HTML may need an external command
		return pagerMsg{msg, plainText(context.Background(), msg, m.cfg.Previewers, width, maxPagerBytes)}
	}
}

func (m *Model) onPager(msg pagerMsg) tea.Cmd {
	if m.mode != modeBrowse {
		return nil
	}
	m.mode = modePager
	m.pager = pager{msg: msg.msg, text: msg.text}
	m.rewrapPager()
	return nil
}

func (m *Model) rewrapPager() {
	if m.mode == modePager {
		width := m.width - 2
		m.pager.lines = append(append(headerLines(m.pager.msg, width, true), ""), textsafe.Wrap(m.pager.text, width)...)
		m.pager.scroll = clamp(m.pager.scroll, 0, len(m.pager.lines)-m.bodyHeight())
	}
	if m.compose.state == composeReady || m.compose.state == composeSending {
		m.compose.layout(m.width - 2)
	}
}
