package ui

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"mailyazi/internal/mail"
)

const (
	staleAfter  = time.Minute // a cached list older than this is reloaded
	maxPageSize = 500
)

// list is one folder, or one search in a folder, with its own position.
type list struct {
	folder   mail.Folder
	query    string
	items    []mail.Envelope
	cursor   int
	top      int // first visible row
	next     string
	pageSize int
	selected map[string]bool // by email ID

	seq     int // number of the newest request; older answers are ignored
	cancel  context.CancelFunc
	loading bool
	loaded  time.Time
	dirty   bool // must be reloaded once the pending changes are done
}

func (l *list) current() *mail.Envelope {
	if l == nil || l.cursor >= len(l.items) {
		return nil
	}
	return &l.items[l.cursor]
}

// targets are the selected emails, or the current one.
func (l *list) targets() []mail.Envelope {
	if l == nil {
		return nil
	}
	if len(l.selected) == 0 {
		if e := l.current(); e != nil {
			return []mail.Envelope{*e}
		}
		return nil
	}
	var out []mail.Envelope
	for _, e := range l.items {
		if l.selected[e.ID] {
			out = append(out, e)
		}
	}
	return out
}

func ids(list []mail.Envelope) []string {
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = e.ID
	}
	return out
}

type foldersMsg struct {
	folders []mail.Folder
	err     error
}

type listMsg struct {
	list *list
	seq  int
	more bool
	page mail.Page
	err  error
}

func (m *Model) loadFolders() tea.Cmd {
	m.foldersLoading = true
	return func() tea.Msg {
		folders, err := m.client.Folders(context.Background())
		return foldersMsg{folders, err}
	}
}

func (m *Model) onFolders(msg foldersMsg) tea.Cmd {
	m.foldersLoading = false
	if msg.err != nil {
		m.fail(msg.err)
		return nil
	}
	m.blocked = false
	keep := ""
	if m.folderCur < len(m.folders) {
		keep = m.folders[m.folderCur].ID
	}
	m.folders = sortFolders(msg.folders)
	if i := m.folderIndex(keep); i >= 0 {
		m.folderCur = i
	}
	m.folderCur = clamp(m.folderCur, 0, len(m.folders)-1)
	// The lists load only now: if the login is wrong, it is tried once.
	if m.cur != nil {
		return m.load(m.cur)
	}
	if len(m.folders) == 0 {
		return m.say("This account has no folders")
	}
	for i, f := range m.folders {
		if f.Role == "inbox" {
			m.folderCur = i
			break
		}
	}
	return m.show(m.folders[m.folderCur], "")
}

func (m *Model) folderIndex(id string) int {
	return slices.IndexFunc(m.folders, func(f mail.Folder) bool { return f.ID == id })
}

// sortFolders puts the well-known folders first and keeps the server's order
// for the others.
func sortFolders(in []mail.Folder) []mail.Folder {
	order := []string{"inbox", "drafts", "sent", "archive", "junk", "trash", "all"}
	rank := func(f mail.Folder) int {
		if i := slices.Index(order, f.Role); i >= 0 {
			return i
		}
		return len(order)
	}
	out := slices.Clone(in)
	slices.SortStableFunc(out, func(a, b mail.Folder) int { return rank(a) - rank(b) })
	return out
}

func (m *Model) openFolder() tea.Cmd {
	if m.folderCur >= len(m.folders) {
		return nil
	}
	m.focus = colList
	return m.show(m.folders[m.folderCur], "")
}

func listKey(folder, query string) string { return folder + "\x00" + query }

// show displays a list: at once if it is cached, and reloads it if it is old.
func (m *Model) show(folder mail.Folder, query string) tea.Cmd {
	key := listKey(folder.ID, query)
	l := m.lists[key]
	if l == nil {
		l = &list{folder: folder, query: query, pageSize: m.cfg.PageSize, selected: map[string]bool{}}
		m.lists[key] = l
	}
	if m.cur != nil && m.cur != l && m.cur.loading {
		m.cur.cancel() // the user moved on
	}
	m.cur = l
	if !l.loading && m.now().Sub(l.loaded) > staleAfter {
		return m.load(l)
	}
	return nil
}

// load fetches the list again from the top, with as many emails as before.
func (m *Model) load(l *list) tea.Cmd {
	l.dirty = false
	for l.pageSize < len(l.items) && l.pageSize < maxPageSize {
		l.pageSize = min(l.pageSize+m.cfg.PageSize, maxPageSize)
	}
	return m.fetch(l, "", false)
}

func (m *Model) loadMore() tea.Cmd {
	l := m.cur
	if l == nil || l.loading {
		return nil
	}
	if l.next == "" {
		return m.say("No more emails")
	}
	return m.fetch(l, l.next, true)
}

func (m *Model) fetch(l *list, token string, more bool) tea.Cmd {
	if l.cancel != nil {
		l.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.seq++
	l.cancel, l.loading = cancel, true
	// Copies: the function below runs in another goroutine.
	seq, folder, query, size := l.seq, l.folder.ID, l.query, l.pageSize
	return func() tea.Msg {
		defer cancel()
		page, err := m.client.Search(ctx, folder, query, size, token)
		return listMsg{l, seq, more, page, err}
	}
}

func (m *Model) onList(msg listMsg) tea.Cmd {
	l := msg.list
	if msg.seq != l.seq {
		return nil
	}
	l.loading = false
	if msg.err != nil {
		m.fail(msg.err)
		return nil
	}
	if msg.more {
		// Mail that arrived meanwhile shifts the pages: skip what we have.
		have := map[string]bool{}
		for _, e := range l.items {
			have[e.ID] = true
		}
		for _, e := range msg.page.Envelopes {
			if !have[e.ID] {
				l.items = append(l.items, e)
			}
		}
	} else {
		keep := ""
		if e := l.current(); e != nil {
			keep = e.ID
		}
		l.items = msg.page.Envelopes
		if i := slices.IndexFunc(l.items, func(e mail.Envelope) bool { return e.ID == keep }); i >= 0 {
			// Stay on the same email, so that a key pressed right after a
			// reload cannot hit a newly arrived one.
			if l.top > 0 {
				l.top += i - l.cursor
			}
			l.cursor = i
		}
		exists := map[string]bool{}
		for _, e := range l.items {
			exists[e.ID] = true
		}
		for id := range l.selected {
			if !exists[id] {
				delete(l.selected, id)
			}
		}
		l.loaded = m.now()
	}
	l.next = msg.page.Next
	l.cursor = clamp(l.cursor, 0, len(l.items)-1)
	m.fail(msg.page.Warning)
	return nil
}

func (m *Model) refresh() tea.Cmd {
	m.client.Resume()
	m.message = ""
	if m.foldersLoading {
		return nil
	}
	return m.loadFolders() // which reloads the list when it succeeds
}

// clampScroll keeps the cursor rows visible.
func (m *Model) clampScroll() {
	h := m.bodyHeight()
	m.folderTop = scrollTo(m.folderCur, m.folderTop, h, len(m.folders))
	if m.cur != nil {
		m.cur.top = scrollTo(m.cur.cursor, m.cur.top, h, len(m.cur.items))
	}
}

func scrollTo(cursor, top, height, total int) int {
	margin := min(3, (height-1)/2) // rows kept visible around the cursor
	top = min(top, cursor-margin)
	top = max(top, cursor+margin-height+1)
	return clamp(top, 0, total-height)
}
