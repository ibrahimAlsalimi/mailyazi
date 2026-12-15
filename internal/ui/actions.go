package ui

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/sahilm/fuzzy"

	"mailyazi/internal/mail"
	"mailyazi/internal/textsafe"
)

// job is a change to the mailbox. Jobs run one after the other, in the order
// they were asked for. The screen shows the result at once; if a job fails,
// the list is loaded again to show the truth.
type job struct {
	label string
	run   func() tea.Msg
}

type jobDoneMsg struct{ result tea.Msg }

func (m *Model) enqueue(label string, run func() tea.Msg) tea.Cmd {
	m.jobs = append(m.jobs, job{label, run})
	return m.nextJob()
}

func (m *Model) nextJob() tea.Cmd {
	if m.running || len(m.jobs) == 0 {
		return nil
	}
	m.running = true
	run := m.jobs[0].run
	return func() tea.Msg { return jobDoneMsg{run()} }
}

func (m *Model) onJobDone(msg jobDoneMsg) tea.Cmd {
	m.running = false
	m.jobs = m.jobs[1:]
	cmd := m.handle(msg.result)
	if next := m.nextJob(); next != nil {
		return tea.Batch(cmd, next)
	}
	if m.cur != nil && m.cur.dirty && !m.blocked {
		return tea.Batch(cmd, m.load(m.cur))
	}
	return cmd
}

// change edits emails in every cached list of a folder.
func (m *Model) change(folder string, ids []string, fn func(*mail.Envelope)) {
	for _, l := range m.lists {
		if l.folder.ID != folder {
			continue
		}
		for i := range l.items {
			if slices.Contains(ids, l.items[i].ID) {
				fn(&l.items[i])
			}
		}
	}
}

// changedMsg ends a flag change, a move or a deletion.
type changedMsg struct {
	folders []string // folders whose lists are out of date
	done    string
	err     error
}

func (m *Model) onChanged(msg changedMsg) tea.Cmd {
	for key, l := range m.lists {
		if !slices.Contains(msg.folders, l.folder.ID) {
			continue
		}
		if l == m.cur {
			l.dirty = true
		} else {
			delete(m.lists, key)
		}
	}
	if msg.err != nil {
		m.fail(msg.err)
		return nil
	}
	if msg.done != "" {
		return m.say(msg.done)
	}
	return nil
}

func (m *Model) toggleRead() tea.Cmd {
	list := m.cur.targets()
	unread := slices.ContainsFunc(list, func(e mail.Envelope) bool { return !e.Seen })
	return m.setFlag(list, mail.Seen, unread, func(e *mail.Envelope) { e.Seen = unread })
}

func (m *Model) toggleStar() tea.Cmd {
	list := m.cur.targets()
	plain := slices.ContainsFunc(list, func(e mail.Envelope) bool { return !e.Flagged })
	return m.setFlag(list, mail.Flagged, plain, func(e *mail.Envelope) { e.Flagged = plain })
}

func (m *Model) setFlag(list []mail.Envelope, flag mail.Flag, on bool, show func(*mail.Envelope)) tea.Cmd {
	if len(list) == 0 || m.blocked {
		return nil
	}
	l, folder, which := m.cur, m.cur.folder.ID, ids(list)
	m.change(folder, which, show)
	return m.enqueue("Saving…", func() tea.Msg {
		err := m.client.SetFlag(context.Background(), folder, which, flag, on)
		msg := changedMsg{err: err}
		if err != nil || l.query != "" { // a search like is:unread changes too
			msg.folders = []string{folder}
		}
		return msg
	})
}

func count(n int) string {
	if n == 1 {
		return "1 email"
	}
	return fmt.Sprintf("%d emails", n)
}

// remove takes emails off the screen while the real change runs.
func (l *list) remove(which []string) {
	before := l.cursor
	for i, e := range l.items {
		if i < before && slices.Contains(which, e.ID) {
			l.cursor--
		}
	}
	l.items = slices.DeleteFunc(slices.Clone(l.items), func(e mail.Envelope) bool { return slices.Contains(which, e.ID) })
	l.cursor = clamp(l.cursor, 0, len(l.items)-1)
	l.selected = map[string]bool{}
}

func (m *Model) moveTo(l *list, which []string, to mail.Folder) tea.Cmd {
	from := l.folder.ID
	l.remove(which)
	return m.enqueue("Moving…", func() tea.Msg {
		err := m.client.Move(context.Background(), from, to.ID, which)
		return changedMsg{[]string{from, to.ID}, "Moved " + count(len(which)) + " to " + to.Name, err}
	})
}

// trash finds the trash folder: the configured one, then the one himalaya
// recognises, then a folder with a usual name.
func (m *Model) trash() (mail.Folder, bool) {
	tests := []func(mail.Folder) bool{
		func(f mail.Folder) bool { return m.cfg.Trash != "" && strings.EqualFold(f.Name, m.cfg.Trash) },
		func(f mail.Folder) bool { return f.Role == "trash" },
		func(f mail.Folder) bool {
			name := strings.ToLower(path.Base(f.Name))
			return name == "trash" || name == "bin" || name == "deleted items"
		},
	}
	for _, test := range tests {
		if i := slices.IndexFunc(m.folders, test); i >= 0 {
			return m.folders[i], true
		}
	}
	return mail.Folder{}, false
}

func describe(list []mail.Envelope) string {
	if len(list) == 1 {
		return fmt.Sprintf("“%s” from %s", textsafe.Cut(list[0].Subject, 60), textsafe.Cut(senderOf(list[0]), 30))
	}
	return count(len(list))
}

func (m *Model) startDelete() tea.Cmd {
	list := m.cur.targets()
	if len(list) == 0 || m.blocked || m.focus == colFolders {
		return nil
	}
	trash, ok := m.trash()
	if !ok {
		m.fail(fmt.Errorf("no trash folder found: set trash = \"NAME\" in %s", "config.toml"))
		return nil
	}
	l, which := m.cur, ids(list)
	if l.folder.ID != trash.ID && l.folder.Role != "trash" {
		// A move, not himalaya's delete: a move can never destroy anything.
		m.ask(confirm{title: "Move to the trash?", text: describe(list),
			yes: func() tea.Cmd { return m.moveTo(l, which, trash) }})
		return nil
	}
	m.ask(confirm{title: "DELETE FOREVER?", strong: true,
		text: describe(list) + "\nAlready in the trash, so this deletes for good. It cannot be undone.",
		yes: func() tea.Cmd {
			l.remove(which)
			return m.enqueue("Deleting…", func() tea.Msg {
				err := m.client.DeleteForever(context.Background(), l.folder.ID, which)
				return changedMsg{[]string{l.folder.ID}, "Deleted " + count(len(which)) + " forever", err}
			})
		}})
	return nil
}

// picker chooses the folder to move to.
type picker struct {
	list    *list
	which   []string
	folders []mail.Folder // every possible target
	matches []mail.Folder
	cursor  int
}

func (m *Model) startMove() tea.Cmd {
	list := m.cur.targets()
	if len(list) == 0 || m.blocked || m.focus == colFolders {
		return nil
	}
	m.picker = picker{list: m.cur, which: ids(list)}
	for _, f := range m.folders {
		if f.ID != m.cur.folder.ID {
			m.picker.folders = append(m.picker.folders, f)
		}
	}
	m.picker.matches = m.picker.folders
	cmd := m.startInput(modePicker, "> ", "")
	m.input.SetWidth(clamp(m.width-12, 1, 30))
	return cmd
}

func (m *Model) pickerKey(k tea.KeyPressMsg) tea.Cmd {
	p := &m.picker
	switch k.String() {
	case "esc":
		m.mode = modeBrowse
	case "up", "ctrl+p", "ctrl+k":
		p.cursor = max(p.cursor-1, 0)
	case "down", "ctrl+n", "ctrl+j":
		p.cursor = clamp(p.cursor+1, 0, len(p.matches)-1)
	case "enter":
		if p.cursor < len(p.matches) {
			m.mode = modeBrowse
			return m.moveTo(p.list, p.which, p.matches[p.cursor])
		}
	default:
		before := m.input.Value()
		cmd := m.updateInput(k)
		if m.input.Value() != before {
			m.filterPicker()
		}
		return cmd
	}
	return nil
}

func (m *Model) filterPicker() {
	p := &m.picker
	p.cursor, p.matches = 0, p.folders
	if text := strings.TrimSpace(m.input.Value()); text != "" {
		names := make([]string, len(p.folders))
		for i, f := range p.folders {
			names[i] = f.Name
		}
		p.matches = nil
		for _, match := range fuzzy.Find(text, names) {
			p.matches = append(p.matches, p.folders[match.Index])
		}
	}
}

func (m *Model) pickerLines(width int) []string {
	out := []string{m.input.View(), ""}
	p := &m.picker
	room := clamp(m.height-10, 1, 12)
	top := clamp(p.cursor-room+1, 0, len(p.matches)-room)
	for i := top; i < len(p.matches) && i < top+room; i++ {
		style := m.styles.plain
		if i == p.cursor {
			style = m.styles.cursor
		}
		out = append(out, style.Render(textsafe.Cell(" "+p.matches[i].Name, width)))
	}
	if len(p.matches) == 0 {
		out = append(out, m.styles.dim.Render("No such folder"))
	}
	return append(out, "", m.styles.dim.Render(textsafe.Cut(count(len(p.which))+"   enter move   esc cancel", width)))
}
