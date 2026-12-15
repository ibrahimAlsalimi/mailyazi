package ui

import (
	"context"
	"fmt"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"mailyazi/internal/mail"
	"mailyazi/internal/textsafe"
)

type attachDialog struct {
	seq        int
	folder, id string
	loading    bool
	items      []mail.Attachment
	cursor     int
	selected   map[string]bool
}

type attachmentsMsg struct {
	seq   int
	items []mail.Attachment
	err   error
}

type downloadedMsg struct {
	items []mail.Attachment
	err   error
}

func (m *Model) startAttachments() tea.Cmd {
	e := m.cur.current()
	if e == nil || m.focus == colFolders {
		return nil
	}
	a := attachDialog{seq: m.attach.seq + 1, folder: m.cur.folder.ID, id: e.ID, loading: true, selected: map[string]bool{}}
	m.attach, m.mode = a, modeAttachments
	return func() tea.Msg {
		items, err := m.client.Attachments(context.Background(), a.folder, a.id)
		return attachmentsMsg{a.seq, items, err}
	}
}

func (m *Model) onAttachments(msg attachmentsMsg) tea.Cmd {
	if msg.seq != m.attach.seq || m.mode != modeAttachments {
		return nil
	}
	m.attach.loading, m.attach.items = false, msg.items
	if msg.err != nil || len(msg.items) == 0 {
		m.mode = modeBrowse
		if msg.err == nil {
			return m.say("This email has no attachments")
		}
		m.fail(msg.err)
	}
	return nil
}

func (m *Model) attachKey(k tea.KeyPressMsg, action string, closing bool) tea.Cmd {
	a := &m.attach
	switch {
	case closing:
		m.mode = modeBrowse
	case a.loading:
	case action == "up":
		a.cursor = max(a.cursor-1, 0)
	case action == "down":
		a.cursor = min(a.cursor+1, len(a.items)-1)
	case action == "select":
		id := a.items[a.cursor].ID
		a.selected[id] = !a.selected[id]
		a.cursor = min(a.cursor+1, len(a.items)-1)
	case action == "open":
		var parts []string
		for _, item := range a.items {
			if a.selected[item.ID] {
				parts = append(parts, item.ID)
			}
		}
		if parts == nil {
			parts = []string{a.items[a.cursor].ID}
		}
		m.mode = modeBrowse
		folder, id, dir := a.folder, a.id, m.cfg.Downloads
		return m.enqueue("Downloading…", func() tea.Msg {
			items, err := m.client.Download(context.Background(), folder, id, parts, dir)
			return downloadedMsg{items, err}
		})
	}
	return nil
}

func (m *Model) onDownloaded(msg downloadedMsg) tea.Cmd {
	if msg.err != nil {
		m.fail(msg.err)
		return nil
	}
	if len(msg.items) == 1 {
		return m.say("Saved " + msg.items[0].Path)
	}
	return m.say(fmt.Sprintf("Saved %d files in %s", len(msg.items), filepath.Clean(m.cfg.Downloads)))
}

func (m *Model) attachLines(width int) []string {
	a := &m.attach
	if a.loading {
		return []string{"Loading…"}
	}
	var out []string
	room := clamp(m.height-9, 1, 15)
	top := clamp(a.cursor-room+1, 0, len(a.items)-room)
	for i := top; i < len(a.items) && i < top+room; i++ {
		item := a.items[i]
		style, mark := m.styles.plain, "  "
		if i == a.cursor {
			style = m.styles.cursor
		}
		if a.selected[item.ID] {
			mark = "┃ "
		}
		info := fmt.Sprintf("  %s  %s", textsafe.Cut(item.Mime, 24), size(item.Size))
		out = append(out, style.Render(textsafe.Cell(mark+textsafe.Cell(item.Filename, width-3-textsafe.Width(info))+info, width)))
	}
	hint := "enter save to " + m.cfg.Downloads + "   space select   esc close"
	return append(out, "", m.styles.dim.Render(textsafe.Cut(hint, width)))
}
