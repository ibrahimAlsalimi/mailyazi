// Package ui is the terminal interface, built on Bubble Tea.
//
// Bubble Tea is an event loop. Update receives one message at a time and is
// the only place that changes the Model, so no locks are needed. Slow work is
// returned as a tea.Cmd: Bubble Tea runs it in a goroutine and feeds its
// result back to Update as another message. View only draws the Model.
//
// Each feature has its own file: list.go (folders and emails), preview.go,
// open.go, search.go, actions.go, attachments.go, compose.go.
package ui

import (
	"context"
	"errors"
	"os/exec"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"mailyazi/internal/config"
	"mailyazi/internal/mail"
	"mailyazi/internal/textsafe"
)

type column int

const (
	colFolders column = iota
	colList
	colPreview
)

// mode says who receives the keys.
type mode int

const (
	modeBrowse mode = iota
	modeHelp
	modeSearch
	modeConfirm
	modeOpening
	modePager
	modePicker
	modeAttachments
	modeCompose
	modeNotice
)

type Model struct {
	client mail.Client
	cfg    config.Config
	styles styles
	keys   map[string]string // key -> action

	// Replaced in tests, which have no clock and no terminal.
	now   func() time.Time
	after func(time.Duration, func(time.Time) tea.Msg) tea.Cmd
	exec  func(*exec.Cmd, tea.ExecCallback) tea.Cmd

	width, height int
	focus         column
	mode          mode

	folders        []mail.Folder
	folderCur      int
	folderTop      int
	foldersLoading bool
	lists          map[string]*list // cache, by folder and query
	cur            *list            // the list on screen, nil at first

	preview preview
	input   textinput.Model // shared by the search line and the folder picker
	confirm confirm
	opening opening
	pager   pager
	picker  picker
	attach  attachDialog
	compose composeDialog
	notice  string // text of modeNotice
	jobs    []job  // changes to the mailbox, run one after the other
	running bool

	message  string // right side of the status bar
	isError  bool
	msgSeq   int
	blocked  bool // a login error stopped himalaya until refresh
	spin     spinner.Model
	spinning bool
}

func New(client mail.Client, cfg config.Config) *Model {
	m := &Model{client: client, cfg: cfg, styles: newStyles(cfg.Colors), keys: map[string]string{},
		now: time.Now, after: tea.Tick, exec: tea.ExecProcess, lists: map[string]*list{}, focus: colList, input: textinput.New(),
		spin: spinner.New(spinner.WithSpinner(spinner.MiniDot))}
	for action, keys := range cfg.Keys {
		for _, k := range keys {
			m.keys[k] = action
		}
	}
	m.foldersLoading = true
	return m
}

func (m *Model) Init() tea.Cmd { return m.loadFolders() }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.handle(msg)
	m.clampScroll()
	cmds := []tea.Cmd{cmd, m.syncPreview()}
	if m.activity() != "" && !m.spinning {
		m.spinning = true
		cmds = append(cmds, m.spin.Tick)
	}
	return m, tea.Batch(cmds...)
}

func (m *Model) handle(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.rewrapPager()
	case spinner.TickMsg:
		if m.activity() == "" {
			m.spinning = false
			return nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return cmd
	case clearMessageMsg:
		if msg.seq == m.msgSeq {
			m.message = ""
		}
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case foldersMsg:
		return m.onFolders(msg)
	case listMsg:
		return m.onList(msg)
	case previewTickMsg:
		return m.onPreviewTick(msg)
	case previewMsg:
		return m.onPreview(msg)
	default:
		return m.handleFeature(msg)
	}
	return nil
}

// action translates a key to the name used in the config. On a keyboard set
// to Arabic, Kitty also tells which physical key was pressed, so the shortcuts
// keep working.
func (m *Model) action(k tea.KeyPressMsg) string {
	if a, ok := m.keys[k.String()]; ok {
		return a
	}
	return m.keys[physical(k)]
}

// physical is the key as a US keyboard would name it, "" if unknown.
func physical(k tea.KeyPressMsg) string {
	base := k.BaseCode
	if base == 0 || k.Mod&^(tea.ModShift|tea.ModCapsLock|tea.ModNumLock) != 0 {
		return ""
	}
	if k.Mod&tea.ModShift != 0 {
		switch {
		case base >= 'a' && base <= 'z':
			base -= 'a' - 'A'
		case base == '/':
			base = '?'
		}
	}
	return string(base)
}

// is reports whether the key is the given letter on any keyboard layout.
func is(k tea.KeyPressMsg, letter string) bool { return k.String() == letter || physical(k) == letter }

func (m *Model) handleKey(k tea.KeyPressMsg) tea.Cmd {
	if k.String() == "ctrl+c" {
		return m.quit()
	}
	if m.mode != modeBrowse {
		return m.handleModeKey(k)
	}
	return m.browse(m.action(k))
}

func (m *Model) browse(action string) tea.Cmd {
	switch action {
	case "quit":
		return m.quit()
	case "help":
		m.mode = modeHelp
	case "left":
		m.focus = max(m.focus-1, colFolders)
	case "right":
		m.focus = min(m.focus+1, colPreview)
	case "up":
		m.moveCursor(-1)
	case "down":
		m.moveCursor(1)
	case "page_up":
		m.moveCursor(-m.bodyHeight() / 2)
	case "page_down":
		m.moveCursor(m.bodyHeight() / 2)
	case "top":
		m.moveCursor(-1 << 30)
	case "bottom":
		m.moveCursor(1 << 30)
	case "refresh":
		return m.refresh()
	case "more":
		return m.loadMore()
	case "open":
		if m.focus == colFolders {
			return m.openFolder()
		}
		return m.browseFeature(action)
	default:
		return m.browseFeature(action)
	}
	return nil
}

func (m *Model) moveCursor(by int) {
	switch {
	case m.focus == colFolders:
		m.folderCur = clamp(m.folderCur+by, 0, len(m.folders)-1)
	case m.focus == colPreview:
		m.preview.scroll = clamp(m.preview.scroll+by, 0, len(m.preview.lines)-m.bodyHeight())
	case m.cur != nil:
		m.cur.cursor = clamp(m.cur.cursor+by, 0, len(m.cur.items)-1)
	}
}

// clamp keeps v in lo..hi, and returns lo when the range is empty.
func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }

type clearMessageMsg struct{ seq int }

// say shows a message for a few seconds.
func (m *Model) say(text string) tea.Cmd {
	m.message, m.isError = textsafe.Line(text), false
	m.msgSeq++
	seq := m.msgSeq
	return m.after(5*time.Second, func(time.Time) tea.Msg { return clearMessageMsg{seq} })
}

// fail shows an error until Esc or the next message. Cancelled work is not an
// error: it only means that the user moved on.
func (m *Model) fail(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	m.message, m.isError = textsafe.Line(err.Error()), true
	m.msgSeq++
	if mail.IsKind(err, mail.Auth) {
		m.blocked = true
		if m.running {
			m.jobs = m.jobs[:1] // the running one; the others would fail too
		}
		m.message = "Login failed, stopped. Fix it, then press " + m.keyName("refresh") + ". " + m.message
	}
}

func (m *Model) keyName(action string) string {
	if keys := m.cfg.Keys[action]; len(keys) > 0 {
		return keys[0]
	}
	return "(no key)"
}
