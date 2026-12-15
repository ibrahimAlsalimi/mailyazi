package ui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

func (m *Model) startInput(mode mode, prompt, value string) tea.Cmd {
	m.mode = mode
	m.input = textinput.New()
	m.input.Prompt = prompt
	m.input.SetValue(value)
	m.input.CursorEnd()
	look := m.input.Styles()
	look.Cursor.Blink = false
	m.input.SetStyles(look)
	m.input.SetWidth(max(m.width-len(prompt)-2, 1))
	return m.input.Focus()
}

func (m *Model) updateInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd
}

func (m *Model) startSearch() tea.Cmd {
	if m.cur == nil {
		return nil
	}
	return m.startInput(modeSearch, " /", m.cur.query)
}

func (m *Model) searchKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		m.mode = modeBrowse
	case "enter":
		m.mode, m.focus = modeBrowse, colList
		return m.show(m.cur.folder, strings.TrimSpace(m.input.Value()))
	default:
		return m.updateInput(k)
	}
	return nil
}

// clear is Esc: one step at a time, the error, the selection, then the search.
func (m *Model) clear() tea.Cmd {
	switch l := m.cur; {
	case m.message != "":
		m.message, m.isError = "", false
	case l == nil:
	case len(l.selected) > 0:
		l.selected = map[string]bool{}
	case l.query != "":
		return m.show(l.folder, "")
	}
	return nil
}

func (m *Model) toggleSelect() {
	e := m.cur.current()
	if e == nil || m.focus == colFolders {
		return
	}
	if m.cur.selected[e.ID] {
		delete(m.cur.selected, e.ID)
	} else {
		m.cur.selected[e.ID] = true
	}
	m.cur.cursor = min(m.cur.cursor+1, len(m.cur.items)-1)
}
