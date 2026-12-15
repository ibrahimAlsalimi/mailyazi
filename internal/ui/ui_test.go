package ui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"mailyazi/internal/config"
	"mailyazi/internal/mail"
	"mailyazi/internal/mail/fake"
	"mailyazi/internal/textsafe"
)

// app drives the Model like Bubble Tea does, but one step at a time.
type app struct {
	t *testing.T
	*Model
	fake *fake.Client
	quit bool
	ran  []*exec.Cmd           // external programs that would have started
	prog func(*exec.Cmd) error // what they do
}

func str(s string) *string { return &s }

func start(t *testing.T, n int) *app {
	t.Helper()
	runtime := t.TempDir()
	os.Chmod(runtime, 0o700)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("EDITOR", "true")
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Viewers = [][]string{{"true", "-p"}}
	cfg.Previewers = nil
	f := fake.New()
	for i := 1; i <= n; i++ {
		f.Add("id-inbox", mail.Message{Envelope: mail.Envelope{Subject: fmt.Sprintf("mail %d", i),
			From: []mail.Address{{Name: "Ann", Email: "ann@example.test"}}}, Text: str(fmt.Sprintf("body %d", i))})
	}
	a := &app{t: t, Model: New(f, cfg), fake: f}
	a.after = func(d time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		if d >= time.Second {
			return nil // messages do not expire in tests
		}
		return func() tea.Msg { return fn(time.Time{}) }
	}
	a.exec = func(c *exec.Cmd, done tea.ExecCallback) tea.Cmd {
		return func() tea.Msg {
			a.ran = append(a.ran, c)
			var err error
			if a.prog != nil {
				err = a.prog(c)
			}
			return done(err)
		}
	}
	a.do(a.Init())
	a.send(tea.WindowSizeMsg{Width: 120, Height: 24})
	return a
}

// do runs a command and everything that follows from it, in order.
func (a *app) do(cmd tea.Cmd) {
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 10000 {
			a.t.Fatal("the program never becomes idle")
		}
		cmd, queue = queue[0], queue[1:]
		if cmd == nil {
			continue
		}
		switch msg := cmd().(type) {
		case nil, spinner.TickMsg: // the animation would run while we wait
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case tea.QuitMsg:
			a.quit = true
		default:
			_, next := a.Update(msg)
			a.check()
			queue = append(queue, next)
		}
	}
}

func (a *app) send(msg tea.Msg) { a.do(func() tea.Msg { return msg }) }

// check draws the screen after every step: each line must fit exactly.
func (a *app) check() {
	a.t.Helper()
	if a.width < minWidth || a.height < minHeight {
		return
	}
	lines := strings.Split(a.View().Content, "\n")
	if len(lines) != a.height {
		a.t.Fatalf("%d lines on a screen of %d", len(lines), a.height)
	}
	for i, l := range lines {
		if w := textsafe.Width(l); w > a.width {
			a.t.Fatalf("line %d is %d wide on a screen of %d: %q", i, w, a.width, l)
		}
	}
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	}
	return tea.KeyPressMsg{Code: []rune(s)[0], Text: s}
}

func (a *app) press(keys ...string) {
	a.t.Helper()
	for _, k := range keys {
		a.send(key(k))
	}
}

func (a *app) screen() string { return textsafe.Block(a.View().Content) }

func (a *app) see(want string) {
	a.t.Helper()
	if !strings.Contains(a.screen(), want) {
		a.t.Fatalf("%q is not on the screen:\n%s", want, a.screen())
	}
}

func (a *app) subject() string {
	if e := a.cur.current(); e != nil {
		return e.Subject
	}
	return ""
}

func TestBrowseAndPages(t *testing.T) {
	a := start(t, 120)
	a.see("INBOX  1/50+")
	a.see("body 120") // the preview
	a.press("G")
	if a.subject() != "mail 71" {
		t.Fatal(a.subject())
	}
	a.press("n")
	a.see("50/100+")
	a.press("n", "n", "G")
	a.see("120/120")
	a.press("g", "j", "j", "h")
	if a.focus != colFolders {
		t.Fatal("h did not change the column")
	}
	a.press("G", "enter") // Trash, empty
	a.see("No emails")
	a.press("h", "g", "enter")
	if a.subject() != "mail 118" {
		t.Errorf("position lost: %s", a.subject())
	}
	if a.fake.Count("ReadSeen") != 0 {
		t.Error("browsing marked something as read")
	}
}

func TestNarrowScreens(t *testing.T) {
	a := start(t, 5)
	for _, w := range []int{160, 100, 99, 80, 64, 63, 40, 20, 10, 5} {
		for _, h := range []int{40, 8, 6, 2} {
			a.height = h
			if w < minWidth || h < minHeight {
				a.Update(tea.WindowSizeMsg{Width: w, Height: h})
				a.View()
				continue
			}
			a.send(tea.WindowSizeMsg{Width: w, Height: h})
			for _, k := range []string{"h", "l", "l", "h", "?", "esc", "m", "esc", "a", "esc", "d", "n", "/", "esc"} {
				a.press(k)
			}
		}
	}
	a.width, a.height = 80, 20
	if l := a.layout(); l.preview != 0 || l.folders == 0 {
		t.Errorf("80 columns must hide the preview only: %+v", l)
	}
	a.width = 50
	if l := a.layout(); l.preview != 0 || l.folders != 0 {
		t.Errorf("50 columns must show the emails only: %+v", l)
	}
}

func TestPreviewWaitsAndCancels(t *testing.T) {
	a := start(t, 10)
	before := a.fake.Count("Read ")
	var late []tea.Cmd
	for range 5 {
		_, cmd := a.Update(key("j"))
		late = append(late, cmd)
	}
	for _, c := range late {
		a.do(c)
	}
	if n := a.fake.Count("Read ") - before; n != 1 {
		t.Errorf("%d previews loaded, want 1", n)
	}
	a.see("body 5")
	a.press("k", "j")
	if n := a.fake.Count("Read ") - before; n != 2 {
		t.Errorf("the cache was not used: %d", n)
	}
}

func TestLateListIsIgnored(t *testing.T) {
	a := start(t, 3)
	a.fake.Add("id-archive", mail.Message{Envelope: mail.Envelope{Subject: "archived"}})
	_, slow := a.Update(key("r"))
	a.do(slow)
	old := a.fetch(a.cur, "", false)
	a.do(a.fetch(a.cur, "", false))
	a.cur.items = a.cur.items[:1]
	a.do(old)
	if len(a.cur.items) != 1 {
		t.Error("an old answer replaced a newer one")
	}
}

func TestOpenMarksReadAndKeepsPosition(t *testing.T) {
	a := start(t, 5)
	id := a.fake.Add("id-inbox", mail.Message{Envelope: mail.Envelope{Subject: "web"}, HTML: str("<p>secret page</p>")})
	a.press("r", "g", "j")
	a.press("k")
	var file string
	a.prog = func(c *exec.Cmd) error {
		file = c.Args[len(c.Args)-1]
		info, err := os.Stat(file)
		text, _ := os.ReadFile(file)
		if err != nil || info.Mode().Perm() != 0o600 || string(text) != "<p>secret page</p>" {
			t.Errorf("bad temp file: %v %v %q", info, err, text)
		}
		return nil
	}
	a.press("enter")
	if len(a.ran) != 1 || a.ran[0].Args[1] != "-p" {
		t.Fatalf("viewer: %v", a.ran)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Error("the temp file was not deleted")
	}
	if a.subject() != "web" || !a.cur.current().Seen || a.fake.Count("ReadSeen id-inbox "+id) != 1 || a.mode != modeBrowse {
		t.Error("wrong state after the viewer")
	}

	a.prog = func(*exec.Cmd) error { return errors.New("exit status 2") }
	a.press("enter")
	a.see("secret page") // the built-in view
	a.press("q")
	if a.quit || a.mode != modeBrowse {
		t.Error("q must only close the view")
	}
	a.press("esc", "j", "enter")
	if len(a.ran) != 2 || a.mode != modePager {
		t.Error("plain text must use the built-in view")
	}
}

func TestSearch(t *testing.T) {
	a := start(t, 12)
	a.press("j", "/", "m", "a", "i", "l", "space", "1", "2", "enter")
	a.see("search: mail 12")
	if len(a.cur.items) != 1 {
		t.Fatal(len(a.cur.items))
	}
	a.press("esc")
	if a.cur.query != "" || a.subject() != "mail 11" {
		t.Error("Esc must return to the folder and position")
	}
	a.fake.Fail["Search"] = &mail.Error{Code: "search-unsupported", Message: "cannot search that"}
	a.press("/", "x", "enter")
	a.see("cannot search that")
}

func TestFlags(t *testing.T) {
	a := start(t, 4)
	a.press("space", "space")
	a.see("2 selected")
	a.press("u", "s")
	box := a.fake.Box("id-inbox")
	if !box[0].Seen || !box[1].Seen || box[2].Seen || !box[0].Flagged || box[2].Flagged {
		t.Errorf("%+v", box)
	}
	a.press("u")
	if a.fake.Box("id-inbox")[0].Seen {
		t.Error("u did not toggle back")
	}
	a.press("esc")
	a.fake.Fail["SetFlag"] = &mail.Error{Message: "refused"}
	a.press("s")
	a.see("refused")
	if a.cur.current().Flagged {
		t.Error("the screen shows a star that was not saved")
	}
}

func TestMoveWithPicker(t *testing.T) {
	a := start(t, 5)
	a.press("j", "space", "space", "m")
	a.see("Move to")
	a.press("w", "r", "k", "enter") // fuzzy: Work
	if n := len(a.fake.Box("id-work")); n != 2 {
		t.Fatalf("%d moved", n)
	}
	a.see("Moved 2 emails to Work")
	if len(a.cur.items) != 3 || a.subject() != "mail 2" || len(a.cur.selected) != 0 {
		t.Errorf("%d left, on %s", len(a.cur.items), a.subject())
	}
}

func TestDelete(t *testing.T) {
	a := start(t, 3)
	a.press("d", "n")
	if len(a.fake.Box("id-inbox")) != 3 {
		t.Fatal("n deleted")
	}
	a.press("d")
	a.see("Move to the trash?")
	a.press("y")
	if len(a.fake.Box("id-trash")) != 1 || a.fake.Count("DeleteForever") != 0 {
		t.Fatal("d must move to the trash")
	}
	a.press("h", "j", "enter", "d")
	a.see("DELETE FOREVER?")
	a.press("y")
	if a.fake.Count("DeleteForever") != 0 {
		t.Fatal("a small y must not be enough")
	}
	a.press("Y")
	if len(a.fake.Box("id-trash")) != 0 {
		t.Fatal("not deleted")
	}
	a.see("forever")
}

func TestFailedMoveComesBack(t *testing.T) {
	a := start(t, 3)
	a.fake.Fail["Move"] = &mail.PartialError{Items: []mail.ItemError{{Message: "locked"}}}
	a.press("d", "y")
	a.see("locked")
	if len(a.cur.items) != 3 {
		t.Error("the email must come back on the screen")
	}
}

func TestLoginErrorStops(t *testing.T) {
	a := start(t, 3)
	a.fake.Fail["SetFlag"] = &mail.Error{Kind: mail.Auth, Message: "LOGIN failed"}
	a.press("s")
	a.see("Login failed, stopped")
	calls := len(a.fake.Calls)
	a.press("u", "s", "d")
	if len(a.fake.Calls) != calls {
		t.Error("kept trying after a login error")
	}
	delete(a.fake.Fail, "SetFlag")
	a.press("r")
	if a.blocked || a.fake.Count("Resume") != 1 || a.cur.current().Flagged {
		t.Error("r must start again from the real state")
	}
}

func TestAttachments(t *testing.T) {
	a := start(t, 1)
	a.press("a")
	a.see("no attachments")
	a.fake.Add("id-inbox", mail.Message{Envelope: mail.Envelope{Subject: "files"}, Text: str("x"),
		Attachments: []mail.Attachment{{ID: "2", Filename: "a.pdf", Size: 2048}, {ID: "3", Filename: "تقرير.pdf"}}})
	a.press("r", "g", "a")
	a.see("a.pdf")
	a.see("تقرير.pdf")
	a.press("space", "space", "enter")
	if a.fake.Count("Download id-inbox") != 1 || !strings.Contains(a.fake.Calls[len(a.fake.Calls)-1], "[2 3]") {
		t.Error(a.fake.Calls[len(a.fake.Calls)-1])
	}
	a.see("Saved 2 files")
}

// write returns an editor that replaces text in the draft.
func write(old, text string) func(*exec.Cmd) error {
	return func(c *exec.Cmd) error {
		file := c.Args[len(c.Args)-1]
		b, _ := os.ReadFile(file)
		return os.WriteFile(file, []byte(strings.Replace(string(b), old, text, 1)), 0o600)
	}
}

func drafts(t *testing.T) int {
	files, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_STATE_HOME"), "mailyazi/drafts/*"))
	return len(files)
}

func TestComposeNeedsConfirmation(t *testing.T) {
	a := start(t, 1)
	a.press("c") // the editor changes nothing
	if drafts(t) != 0 || a.mode != modeBrowse {
		t.Fatal("an empty draft must be discarded")
	}
	a.prog = write("To: \n", "To: bob@example.test\n")
	a.press("c")
	a.see("Send this message?")
	a.see("To: bob@example.test")
	a.press("enter", "Y", "space", "j")
	if a.fake.Count("Send") != 0 {
		t.Fatal("sent without y")
	}
	a.press("n")
	a.see("draft is kept at")
	if a.fake.Count("Send") != 0 || drafts(t) != 1 {
		t.Fatal("n must keep the draft and send nothing")
	}
	a.press("enter", "c", "y")
	if len(a.fake.Sent) != 1 || drafts(t) != 1 {
		t.Fatalf("%d sent, %d drafts", len(a.fake.Sent), drafts(t))
	}
	a.see("Sent")
}

func TestReplyAndProblems(t *testing.T) {
	a := start(t, 1)
	a.prog = write("To: Ann <ann@example.test>\n", "To: \n")
	a.press("R")
	a.see("To line is empty")
	a.prog = write("To: \n", "To: ann@example.test\n")
	a.press("e")
	a.see("> quoted")
	a.press("y")
	if len(a.fake.Sent) != 1 || a.fake.Sent[0].Kind != mail.Reply || a.fake.Sent[0].Source.Folder != "id-inbox" {
		t.Fatalf("%+v", a.fake.Sent)
	}
}

func TestSendFailuresKeepTheDraft(t *testing.T) {
	for want, err := range map[string]error{
		"Sending failed: no route": &mail.Error{Message: "no route"},
		"MAY have been sent":       &mail.Error{Kind: mail.Timeout, Message: "late"},
		"WAS SENT":                 &mail.PartialError{Items: []mail.ItemError{{Message: "no copy"}}},
	} {
		a := start(t, 1)
		a.prog = write("To: \n", "To: bob@example.test\n")
		a.fake.Fail["Send"] = err
		a.press("c", "y")
		a.see(want)
		if drafts(t) != 1 || a.fake.Count("Send") != 1 {
			t.Errorf("%s: %d drafts, %d tries", want, drafts(t), a.fake.Count("Send"))
		}
	}
}

func TestArabicKeyboard(t *testing.T) {
	a := start(t, 3)
	a.send(tea.KeyPressMsg{Code: 'ت', Text: "ت", BaseCode: 'j'})
	if a.subject() != "mail 2" {
		t.Error("the j key does not work on an Arabic layout")
	}
	a.send(tea.KeyPressMsg{Code: 'ل', Text: "لأ", BaseCode: 'g', Mod: tea.ModShift})
	if a.subject() != "mail 1" {
		t.Error("Shift+g does not work on an Arabic layout")
	}
}

func TestHostileTextCannotReachTheTerminal(t *testing.T) {
	a := start(t, 0)
	evil := "\x1b]0;owned\x07\x1b[2Jx‮gpj"
	a.fake.Add("id-inbox", mail.Message{Envelope: mail.Envelope{Subject: evil, From: []mail.Address{{Name: evil}}}, Text: str(evil)})
	a.press("r")
	for range 2 {
		for _, bad := range []string{"\x1b]0;", "\x07", "\x1b[2J", "‮"} {
			if strings.Contains(a.View().Content, bad) {
				t.Errorf("%q reached the screen", bad)
			}
		}
		a.press("enter")
	}
}

func TestQuit(t *testing.T) {
	a := start(t, 1)
	a.running, a.jobs = true, []job{{label: "Moving…"}}
	a.press("q")
	a.see("Quit anyway?")
	if a.quit {
		t.Fatal("quit while working")
	}
	a.press("y")
	if !a.quit {
		t.Fatal("y must quit")
	}
}
