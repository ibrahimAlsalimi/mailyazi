package himalaya

import (
	"context"
	"os"
	"strconv"
	"time"

	"mailyazi/internal/mail"
	"mailyazi/internal/textsafe"
)

// Values that come from outside are written as --flag=value, and IDs and
// queries follow "--", so a leading hyphen can never turn into an option.

type jsonAddress struct{ Name, Email string }

type jsonAttachment struct {
	ID, Filename, Mime, Role, Path string
	Size                           int64
}

type jsonEnvelope struct {
	ID            string
	Subject       string
	From, To      []jsonAddress
	Date          string
	Flags         []struct{ Raw, Iana string }
	HasAttachment bool
}

func addresses(in []jsonAddress) []mail.Address {
	out := make([]mail.Address, len(in))
	for i, a := range in {
		out[i] = mail.Address{Name: textsafe.Line(a.Name), Email: textsafe.Line(a.Email)}
	}
	return out
}

func attachments(in []jsonAttachment, all bool) []mail.Attachment {
	var out []mail.Attachment
	for _, a := range in {
		if !all && a.Role != "attachment" {
			continue
		}
		name := textsafe.Line(a.Filename)
		if name == "" {
			name = "(no name)"
		}
		out = append(out, mail.Attachment{ID: a.ID, Filename: name, Mime: textsafe.Line(a.Mime),
			Size: a.Size, Path: textsafe.Line(a.Path)})
	}
	return out
}

func (e jsonEnvelope) convert() mail.Envelope {
	out := mail.Envelope{ID: e.ID, Subject: textsafe.Line(e.Subject), From: addresses(e.From),
		To: addresses(e.To), HasAttachment: e.HasAttachment}
	out.Date, _ = time.Parse(time.RFC3339, e.Date)
	for _, f := range e.Flags {
		switch f.Iana {
		case "seen":
			out.Seen = true
		case "flagged":
			out.Flagged = true
		case "answered":
			out.Answered = true
		}
	}
	return out
}

func (c *Client) Folders(ctx context.Context) ([]mail.Folder, error) {
	var body struct {
		Mailboxes []struct {
			ID, Name, Role string
			Total, Unread  *int
		}
	}
	err := c.run(ctx, c.opt.Timeout, "", &body, "mailbox", "list")
	var out []mail.Folder
	for _, b := range body.Mailboxes {
		name := textsafe.Line(b.Name)
		if name == "" {
			name = textsafe.Line(b.ID)
		}
		out = append(out, mail.Folder{ID: b.ID, Name: name, Role: b.Role, Total: b.Total, Unread: b.Unread})
	}
	if _, partial := err.(*mail.PartialError); partial && len(out) > 0 {
		err = nil // the folders that could be read are still useful
	}
	return out, err
}

func (c *Client) Search(ctx context.Context, folder, query string, pageSize int, token string) (mail.Page, error) {
	args := []string{"envelope", "search", "--sort=newest-first",
		"--page-size=" + strconv.Itoa(pageSize), "--mailbox=" + folder}
	if c.opt.HasAttachment {
		args = append(args, "--has-attachment")
	}
	if token != "" {
		args = append(args, "--page-token="+token)
	}
	if query != "" {
		args = append(args, "--", query)
	}
	var body struct {
		Envelopes []jsonEnvelope
		NextPage  string
	}
	err := c.run(ctx, c.opt.Timeout, "", &body, args...)
	page := mail.Page{Next: body.NextPage}
	for _, e := range body.Envelopes {
		page.Envelopes = append(page.Envelopes, e.convert())
	}
	if partial, ok := err.(*mail.PartialError); ok {
		page.Warning, err = partial, nil
	}
	return page, err
}

func (c *Client) Read(ctx context.Context, folder, id string, markSeen bool) (mail.Message, error) {
	args := []string{"message", "read", "--mailbox=" + folder}
	if markSeen {
		args = append(args, "--seen")
	}
	var body struct {
		jsonEnvelope
		Headers    struct{ Cc []jsonAddress }
		Text, HTML *string
		Parts      []jsonAttachment
	}
	if err := c.run(ctx, c.opt.Timeout, "", &body, append(args, "--", id)...); err != nil {
		return mail.Message{}, err
	}
	return mail.Message{Envelope: body.convert(), Cc: addresses(body.Headers.Cc),
		Text: body.Text, HTML: body.HTML, Attachments: attachments(body.Parts, false)}, nil
}

func (c *Client) SetFlag(ctx context.Context, folder string, ids []string, flag mail.Flag, on bool) error {
	verb := "remove"
	if on {
		verb = "add"
	}
	args := []string{"flag", verb, "--flag=" + string(flag), "--mailbox=" + folder, "--"}
	return c.run(ctx, c.opt.Timeout, "", nil, append(args, ids...)...)
}

func (c *Client) Move(ctx context.Context, from, to string, ids []string) error {
	args := []string{"message", "move", "--from=" + from, "--to=" + to, "--"}
	return c.run(ctx, c.opt.Timeout, "", nil, append(args, ids...)...)
}

func (c *Client) DeleteForever(ctx context.Context, trash string, ids []string) error {
	args := []string{"message", "delete", "--mailbox=" + trash, "--"}
	return c.run(ctx, c.opt.Timeout, "", nil, append(args, ids...)...)
}

func (c *Client) Attachments(ctx context.Context, folder, id string) ([]mail.Attachment, error) {
	var body struct{ Attachments []jsonAttachment }
	err := c.run(ctx, c.opt.Timeout, "", &body, "attachment", "list", "--mailbox="+folder, "--", id)
	return attachments(body.Attachments, true), err
}

// Download relies on himalaya to clean file names and to add a number instead
// of overwriting; the integration tests check both.
func (c *Client) Download(ctx context.Context, folder, id string, parts []string, dir string) ([]mail.Attachment, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var body struct{ Attachments []jsonAttachment }
	args := []string{"attachment", "download", "--mailbox=" + folder, "--dir=" + dir, "--", id}
	err := c.run(ctx, c.opt.SendTimeout, "", &body, append(args, parts...)...)
	return attachments(body.Attachments, true), err
}

type jsonComposed struct {
	From        jsonAddress
	To, Cc, Bcc []jsonAddress
	Subject     string
	Body        string
	Attachments []jsonAttachment
}

func (b jsonComposed) convert() mail.Composed {
	return mail.Composed{From: addresses([]jsonAddress{b.From})[0], To: addresses(b.To), Cc: addresses(b.Cc),
		Bcc: addresses(b.Bcc), Subject: textsafe.Line(b.Subject), Body: textsafe.Block(b.Body),
		Attachments: attachments(b.Attachments, true)}
}

func (c *Client) Template(ctx context.Context, kind mail.Kind, src mail.Source) (mail.Composed, error) {
	verb := "reply"
	if kind == mail.Forward {
		verb = "forward"
	}
	args := []string{"message", verb, "--mailbox=" + src.Folder, "--body=", "--posting-style=top"}
	if src.Headline != "" {
		args = append(args, "--quote-headline="+src.Headline)
	}
	if kind == mail.ReplyAll {
		args = append(args, "--all")
	}
	var body jsonComposed
	err := c.run(ctx, c.opt.Timeout, "", &body, append(args, "--", src.ID)...)
	return body.convert(), err
}

// draftArgs is shared by Check and Send, so what is confirmed is what is sent.
// The body travels on standard input. --all is never used here: it would add
// back people the user removed.
func draftArgs(d mail.Draft) []string {
	verb := map[mail.Kind]string{mail.New: "compose", mail.Reply: "reply", mail.ReplyAll: "reply", mail.Forward: "forward"}[d.Kind]
	args := []string{"message", verb, "--to=" + d.To, "--subject=" + d.Subject}
	if d.Cc != "" {
		args = append(args, "--cc="+d.Cc)
	}
	if d.Bcc != "" {
		args = append(args, "--bcc="+d.Bcc)
	}
	for _, path := range d.Attach {
		args = append(args, "--attach="+path)
	}
	if d.Kind != mail.New {
		// The draft already holds the quoted text.
		args = append(args, "--mailbox="+d.Source.Folder, "--posting-style=none")
	}
	return args
}

func withSource(args []string, d mail.Draft) []string {
	if d.Kind == mail.New {
		return args
	}
	return append(args, "--", d.Source.ID)
}

func (c *Client) Check(ctx context.Context, d mail.Draft) (mail.Composed, error) {
	var body jsonComposed
	err := c.run(ctx, c.opt.Timeout, d.Body, &body, withSource(draftArgs(d), d)...)
	return body.convert(), err
}

func (c *Client) Send(ctx context.Context, d mail.Draft) error {
	var receipt struct{ Sent, Queued bool }
	err := c.run(ctx, c.opt.SendTimeout, d.Body, &receipt, withSource(append(draftArgs(d), "--send"), d)...)
	if err == nil && !receipt.Sent && !receipt.Queued {
		return &mail.Error{Message: "himalaya did not confirm that the message was sent"}
	}
	return err
}
