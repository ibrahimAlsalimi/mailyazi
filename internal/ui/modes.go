package ui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mailyazi/internal/textsafe"
)

// This file connects the features to the model: which one gets a key or a
// message, and which one draws over the columns.

func (m *Model) handleFeature(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case openMsg:
		return m.onOpen(msg)
	case pagerMsg:
		return m.onPager(msg)
	case viewerDoneMsg:
		return m.onViewerDone(msg)
	case jobDoneMsg:
		return m.onJobDone(msg)
	case changedMsg:
		return m.onChanged(msg)
	case attachmentsMsg:
		return m.onAttachments(msg)
	case downloadedMsg:
		return m.onDownloaded(msg)
	case templateMsg:
		return m.onTemplate(msg)
	case editorDoneMsg:
		return m.onEditorDone(msg)
	case checkedMsg:
		return m.onChecked(msg)
	case sentMsg:
		return m.onSent(msg)
	}
	if m.mode == modeSearch || m.mode == modePicker { // pasted text, cursor blink
		return m.updateInput(msg)
	}
	return nil
}

func (m *Model) browseFeature(action string) tea.Cmd {
	switch action {
	case "open":
		return m.openEmail()
	case "select":
		m.toggleSelect()
	case "clear":
		return m.clear()
	case "search":
		return m.startSearch()
	case "read":
		return m.toggleRead()
	case "star":
		return m.toggleStar()
	case "move":
		return m.startMove()
	case "delete":
		return m.startDelete()
	case "attachments":
		return m.startAttachments()
	case "compose", "reply", "reply_all", "forward":
		return m.startCompose(action)
	}
	return nil
}

func (m *Model) handleModeKey(k tea.KeyPressMsg) tea.Cmd {
	action := m.action(k)
	closing := action == "clear" || action == "quit" || k.String() == "esc"
	switch m.mode {
	case modeHelp:
		switch {
		case closing || action == "help":
			m.mode, m.pager.scroll = modeBrowse, 0
		case action == "down":
			m.pager.scroll++
		case action == "up":
			m.pager.scroll = max(m.pager.scroll-1, 0)
		}
	case modeNotice:
		if closing || action == "open" {
			m.mode = modeBrowse
		}
	case modeSearch:
		return m.searchKey(k)
	case modePicker:
		return m.pickerKey(k)
	case modeConfirm:
		return m.confirmKey(k, closing)
	case modeOpening:
		if closing {
			m.opening.cancel()
			m.opening.seq++
			m.mode = modeBrowse
		}
	case modePager:
		if closing || action == "left" {
			m.mode, m.pager = modeBrowse, pager{}
			return nil
		}
		m.pager.scroll = m.scrollBy(m.pager.scroll, action, len(m.pager.lines))
	case modeAttachments:
		return m.attachKey(k, action, closing)
	case modeCompose:
		return m.composeKey(k, action, closing)
	}
	return nil
}

// scrollBy applies a movement key to a scrolled text.
func (m *Model) scrollBy(pos int, action string, total int) int {
	h := m.bodyHeight()
	switch action {
	case "down":
		pos++
	case "up":
		pos--
	case "page_down":
		pos += h / 2
	case "page_up":
		pos -= h / 2
	case "select": // space
		pos += h - 1
	case "top":
		pos = 0
	case "bottom":
		pos = total
	}
	return clamp(pos, 0, total-h)
}

// confirm is a question. A strong one needs a capital Y, so that the reflex of
// pressing y is not enough.
type confirm struct {
	title, text string
	strong      bool
	yes         func() tea.Cmd
	back        mode
}

func (m *Model) ask(c confirm) {
	c.back = m.mode
	if m.mode == modeConfirm { // replaces another question, which is dropped
		c.back = m.confirm.back
	}
	m.confirm, m.mode = c, modeConfirm
}

func (m *Model) confirmKey(k tea.KeyPressMsg, closing bool) tea.Cmd {
	c := m.confirm
	switch {
	case c.strong && is(k, "Y"), !c.strong && (is(k, "y") || is(k, "Y")):
		m.mode = c.back
		return c.yes()
	case closing, is(k, "n"), is(k, "N"):
		m.mode = c.back
	}
	return nil
}

func (m *Model) quit() tea.Cmd {
	sending := m.compose.state == composeSending
	if (m.running || sending) && !(m.mode == modeConfirm && m.confirm.title == quitTitle) {
		text := "The mailbox is still being changed."
		if sending {
			text = "A message is being sent."
		}
		m.ask(confirm{title: quitTitle, text: text + " Quit anyway?", yes: func() tea.Cmd { return tea.Quit }})
		return nil
	}
	return tea.Quit
}

const quitTitle = "Still working"

// fullScreen returns the lines that replace the columns, or nil.
func (m *Model) fullScreen() []string {
	mode := m.mode
	if mode == modeConfirm {
		mode = m.confirm.back
	}
	var lines []string
	scroll := 0
	switch {
	case mode == modePager:
		lines, scroll = m.pager.lines, m.pager.scroll
	case mode == modeCompose && (m.compose.state == composeReady || m.compose.state == composeSending):
		lines, scroll = m.compose.lines, m.compose.scroll
	default:
		return nil
	}
	h := m.bodyHeight()
	var out []string
	for i := clamp(scroll, 0, len(lines)-1); i < len(lines) && len(out) < h; i++ {
		out = append(out, m.headerStyle(lines, i).Render(textsafe.Cell(" "+lines[i], m.width)))
	}
	return fill(out, m.width, h)
}

// promptLine replaces the status bar, "" for none.
func (m *Model) promptLine() string {
	hint := func(s string) string { return m.styles.accent.Render(textsafe.Cell(" "+s, m.width)) }
	switch {
	case m.mode == modeSearch:
		return m.input.View()
	case m.mode == modePager:
		return hint(fmt.Sprintf("%s/%s scroll   %s back", m.keyName("down"), m.keyName("up"), m.keyName("quit")))
	case m.mode == modeCompose && m.compose.state == composeReady:
		return hint("Send this message?   y send   e edit again   n do not send, keep the draft")
	}
	return ""
}

// dialog returns the box drawn over the screen, "" for none.
func (m *Model) dialog() string {
	width := clamp(m.width-8, 10, 72)
	var title string
	var lines []string
	border := m.styles.accent
	switch m.mode {
	case modeHelp:
		title, lines = "Keys", m.helpLines(width)
		room := max(m.height-6, 1)
		m.pager.scroll = clamp(m.pager.scroll, 0, len(lines)-room)
		lines = lines[m.pager.scroll:min(m.pager.scroll+room, len(lines))]
	case modeNotice:
		title, lines = "Notice", append(textsafe.Wrap(m.notice, width), "", m.keyName("open")+" to close")
		border = m.styles.err
	case modeConfirm:
		title, lines = m.confirm.title, append(textsafe.Wrap(m.confirm.text, width), "", "y yes   n no")
		if m.confirm.strong {
			border = m.styles.err
			lines[len(lines)-1] = "Y (capital) delete forever   n keep"
		}
	case modePicker:
		title, lines = "Move to", m.pickerLines(width)
	case modeAttachments:
		title, lines = "Attachments", m.attachLines(width)
	case modeCompose:
		title, lines = m.compose.box(width)
	}
	if title == "" {
		return ""
	}
	// On a short window the middle is dropped, never the last line, which
	// explains the keys.
	if room := m.height - 4; len(lines) > room {
		lines = append(slices.Clone(lines[:room-1]), lines[len(lines)-1])
	}
	body := border.Render(textsafe.Cell(title, width)) + "\n\n" + strings.Join(lines, "\n")
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border.GetForeground()).Padding(0, 1).MaxWidth(m.width).Render(body)
}

var help = [][2]string{
	{"up", "move up"}, {"down", "move down"}, {"top", "go to the top"}, {"bottom", "go to the bottom"},
	{"page_up", "half a page up"}, {"page_down", "half a page down"},
	{"left", "column to the left"}, {"right", "column to the right"},
	{"open", "open the folder or the email"}, {"select", "select or unselect"}, {"clear", "clear selection, search or error"},
	{"search", "search, e.g. from:ann is:unread tea"}, {"refresh", "refresh"}, {"more", "load more emails"},
	{"read", "mark read or unread"}, {"star", "star or unstar"}, {"move", "move to a folder"}, {"delete", "move to the trash"},
	{"attachments", "list and download attachments"},
	{"compose", "write a message"}, {"reply", "reply"}, {"reply_all", "reply to all"}, {"forward", "forward"},
	{"help", "this help"}, {"quit", "quit"},
}

func (m *Model) helpLines(width int) []string {
	var out []string
	for _, h := range help {
		keys := slices.Clone(m.cfg.Keys[h[0]])
		out = append(out, textsafe.Cell(textsafe.Cell(strings.Join(keys, " "), 16)+" "+h[1], width))
	}
	return out
}
