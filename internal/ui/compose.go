package ui

import (
	"context"
	"errors"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"mailyazi/internal/compose"
	"mailyazi/internal/mail"
	"mailyazi/internal/textsafe"
)

// The steps of writing a message. Only composeReady accepts y, and only that
// key reaches Client.Send.
type composeState int

const (
	composeIdle     composeState = iota
	composeLoading               // himalaya prepares the quoted text
	composeEditing               // $EDITOR has the terminal
	composeChecking              // himalaya builds the final message
	composeProblem               // the draft cannot be sent as it is
	composeReady                 // waiting for y, e or n
	composeSending
)

type composeDialog struct {
	seq      int
	state    composeState
	kind     mail.Kind
	source   mail.Source
	path     string // the draft file
	original string // its first content, to notice that nothing was written
	draft    mail.Draft
	final    mail.Composed
	problem  string
	lines    []string
	scroll   int
}

type templateMsg struct {
	seq  int
	text mail.Composed
	err  error
}
type editorDoneMsg struct{ err error }
type checkedMsg struct {
	seq   int
	final mail.Composed
	err   error
}
type sentMsg struct{ err error }

func (m *Model) startCompose(action string) tea.Cmd {
	kind := map[string]mail.Kind{"compose": mail.New, "reply": mail.Reply, "reply_all": mail.ReplyAll, "forward": mail.Forward}[action]
	c := composeDialog{seq: m.compose.seq + 1, kind: kind}
	if kind == mail.New {
		m.compose = c
		return m.firstEdit(mail.Composed{})
	}
	e := m.cur.current()
	if e == nil || m.focus == colFolders {
		return nil
	}
	headline := senderOf(*e) + " wrote:"
	if !e.Date.IsZero() {
		headline = "On " + e.Date.Local().Format("2 Jan 2006, 15:04") + ", " + headline
	}
	c.source = mail.Source{Folder: m.cur.folder.ID, ID: e.ID, Headline: headline}
	c.state = composeLoading
	m.compose, m.mode = c, modeCompose
	return func() tea.Msg {
		text, err := m.client.Template(context.Background(), c.kind, c.source)
		return templateMsg{c.seq, text, err}
	}
}

func (m *Model) onTemplate(msg templateMsg) tea.Cmd {
	if msg.seq != m.compose.seq || m.compose.state != composeLoading {
		return nil
	}
	if msg.err != nil {
		m.closeCompose()
		m.fail(msg.err)
		return nil
	}
	return m.firstEdit(msg.text)
}

func (m *Model) firstEdit(text mail.Composed) tea.Cmd {
	c := &m.compose
	c.original = compose.Text(text)
	path, err := compose.Create(compose.Dir(), c.kind, c.original)
	if err != nil {
		m.closeCompose()
		m.fail(fmt.Errorf("cannot create the draft: %w", err))
		return nil
	}
	c.path = path
	return m.edit()
}

func (m *Model) edit() tea.Cmd {
	cmd, err := compose.Editor(m.compose.path)
	if err != nil {
		m.keepDraft(err.Error() + ".")
		return nil
	}
	m.compose.state, m.mode = composeEditing, modeCompose
	return m.exec(cmd, func(err error) tea.Msg { return editorDoneMsg{err} })
}

func (m *Model) onEditorDone(msg editorDoneMsg) tea.Cmd {
	c := &m.compose
	if c.state != composeEditing {
		return nil
	}
	if msg.err != nil {
		m.keepDraft("The editor failed: " + msg.err.Error() + ".")
		return nil
	}
	text, err := os.ReadFile(c.path)
	if err != nil {
		m.closeCompose()
		m.fail(fmt.Errorf("cannot read the draft: %w", err))
		return nil
	}
	if string(text) == c.original {
		os.Remove(c.path)
		m.closeCompose()
		return m.say("Nothing was written, draft discarded")
	}
	c.original = "" // from now on the draft is worth keeping
	c.draft, err = compose.Parse(string(text))
	if err != nil {
		c.state, c.problem = composeProblem, err.Error()
		return nil
	}
	c.draft.Kind, c.draft.Source = c.kind, c.source
	c.state = composeChecking
	seq, draft := c.seq, c.draft
	return func() tea.Msg {
		final, err := m.client.Check(context.Background(), draft)
		return checkedMsg{seq, final, err}
	}
}

func (m *Model) onChecked(msg checkedMsg) tea.Cmd {
	c := &m.compose
	if msg.seq != c.seq || c.state != composeChecking {
		return nil
	}
	if msg.err == nil && len(msg.final.To) == 0 {
		msg.err = errors.New("himalaya found no recipient in the To line")
	}
	if msg.err != nil {
		c.state, c.problem = composeProblem, textsafe.Line(msg.err.Error())
		if mail.IsKind(msg.err, mail.Auth) {
			m.fail(msg.err)
		}
		return nil
	}
	c.state, c.final, c.scroll = composeReady, msg.final, 0
	c.layout(m.width - 2)
	return nil
}

// layout shows what himalaya understood, not what was typed: these are the
// addresses the message really goes to. Nothing here is cut short.
func (c *composeDialog) layout(width int) {
	f := c.final
	c.lines = nil
	add := func(name, value string) {
		if value != "" {
			c.lines = append(c.lines, textsafe.Wrap(name+": "+value, width)...)
		}
	}
	subject := f.Subject
	if subject == "" {
		subject = "(empty)"
	}
	add("Subject", subject)
	add("From", f.From.Full())
	add("To", mail.JoinAddresses(f.To))
	add("Cc", mail.JoinAddresses(f.Cc))
	add("Bcc", mail.JoinAddresses(f.Bcc))
	for _, a := range f.Attachments {
		add("File", fmt.Sprintf("%s (%s)", a.Filename, size(a.Size)))
	}
	c.lines = append(append(c.lines, ""), textsafe.Wrap(f.Body, width)...)
}

func (m *Model) composeKey(k tea.KeyPressMsg, action string, closing bool) tea.Cmd {
	c := &m.compose
	switch c.state {
	case composeLoading:
		if closing {
			m.closeCompose()
		}
	case composeProblem:
		switch {
		case is(k, "e"):
			return m.edit()
		case closing, is(k, "n"):
			m.keepDraft("Not sent.")
		}
	case composeReady:
		switch {
		case is(k, "y"):
			c.state = composeSending
			draft := c.draft
			return func() tea.Msg { return sentMsg{m.client.Send(context.Background(), draft)} }
		case is(k, "e"):
			return m.edit()
		case closing, is(k, "n"):
			m.keepDraft("Not sent.")
		default:
			c.scroll = m.scrollBy(c.scroll, action, len(c.lines))
		}
	}
	return nil // nothing can interrupt checking and sending
}

func (m *Model) onSent(msg sentMsg) tea.Cmd {
	path := m.compose.path
	for key, l := range m.lists { // the copy belongs in this folder
		if l.folder.Role == "sent" && l != m.cur {
			delete(m.lists, key)
		}
	}
	var partial *mail.PartialError
	switch {
	case msg.err == nil:
		if err := os.Remove(path); err != nil {
			m.keepDraft("The message was sent, but its draft could not be deleted.")
			return nil
		}
		m.closeCompose()
		return m.say("Sent")
	case errors.As(msg.err, &partial):
		m.keepDraft("The message WAS SENT, do not send it again. A later step failed: " + partial.Error() + ".")
	case mail.IsKind(msg.err, mail.Timeout):
		m.keepDraft("No answer in time. The message MAY have been sent: look in your Sent folder before trying again.")
	default:
		m.fail(msg.err)
		m.keepDraft("Sending failed: " + msg.err.Error() + ".")
	}
	return nil
}

// keepDraft closes the dialog and says where the draft is.
func (m *Model) keepDraft(text string) {
	m.notice = text + "\n\nThe draft is kept at:\n" + m.compose.path
	m.closeCompose()
	m.mode = modeNotice
}

func (m *Model) closeCompose() {
	m.compose = composeDialog{seq: m.compose.seq}
	m.mode = modeBrowse
}

// PendingDraft is the draft that was open when the program ended, "" for none.
func (m *Model) PendingDraft() string { return m.compose.path }

func (c *composeDialog) box(width int) (string, []string) {
	switch c.state {
	case composeLoading, composeChecking:
		return "Compose", []string{"Preparing…"}
	case composeSending:
		return "Compose", []string{"Sending…"}
	case composeProblem:
		return "The draft has a problem", append(textsafe.Wrap(c.problem, width), "", "e edit again   n close, keep the draft")
	}
	return "", nil
}
