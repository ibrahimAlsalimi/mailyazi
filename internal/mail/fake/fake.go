// Package fake is an in-memory mail.Client for tests.
package fake

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mailyazi/internal/mail"
)

type Client struct {
	mu      sync.Mutex
	folders []mail.Folder
	boxes   map[string][]mail.Message
	nextID  int

	Calls []string         // every call, as "Name args"
	Fail  map[string]error // error to return, by method name
	Sent  []mail.Draft
}

var _ mail.Client = (*Client)(nil)

func New() *Client {
	return &Client{boxes: map[string][]mail.Message{}, nextID: 1000, Fail: map[string]error{},
		folders: []mail.Folder{{ID: "id-inbox", Name: "INBOX", Role: "inbox"}, {ID: "id-archive", Name: "Archive"},
			{ID: "id-work", Name: "Work"}, {ID: "id-trash", Name: "Trash", Role: "trash"}}}
}

// Add puts a message on top of a folder and returns its ID.
func (c *Client) Add(folder string, m mail.Message) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.add(folder, m)
}

func (c *Client) add(folder string, m mail.Message) string {
	c.nextID++
	m.ID = strconv.Itoa(c.nextID)
	if m.Date.IsZero() {
		m.Date = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	}
	c.boxes[folder] = append([]mail.Message{m}, c.boxes[folder]...)
	return m.ID
}

// Box returns a copy of a folder's messages.
func (c *Client) Box(folder string) []mail.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.boxes[folder])
}

// Count returns how many calls start with prefix.
func (c *Client) Count(prefix string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.Calls {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

// begin records the call. The caller holds the lock until it returns.
func (c *Client) begin(ctx context.Context, name string, args ...any) error {
	c.Calls = append(c.Calls, strings.TrimSpace(name+" "+strings.Trim(fmt.Sprint(args...), "[]")))
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.Fail[name]
}

func (c *Client) index(folder, id string) int {
	return slices.IndexFunc(c.boxes[folder], func(m mail.Message) bool { return m.ID == id })
}

func notFound(id string) mail.ItemError {
	return mail.ItemError{ID: id, Code: "message-not-found", Message: "Message not found in the mailbox"}
}

func (c *Client) Folders(ctx context.Context) ([]mail.Folder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(ctx, "Folders"); err != nil {
		return nil, err
	}
	return slices.Clone(c.folders), nil
}

func (c *Client) Search(ctx context.Context, folder, query string, size int, token string) (mail.Page, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(ctx, "Search", folder, " ", query); err != nil {
		return mail.Page{}, err
	}
	var all []mail.Envelope
	for _, m := range c.boxes[folder] {
		if strings.Contains(strings.ToLower(m.Subject), strings.ToLower(query)) {
			all = append(all, m.Envelope)
		}
	}
	page := 1
	if token != "" {
		page, _ = strconv.Atoi(token)
	}
	from := min((page-1)*size, len(all))
	to := min(from+size, len(all))
	out := mail.Page{Envelopes: all[from:to]}
	if to < len(all) {
		out.Next = strconv.Itoa(page + 1)
	}
	return out, nil
}

func (c *Client) Read(ctx context.Context, folder, id string, seen bool) (mail.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	name := "Read"
	if seen {
		name = "ReadSeen"
	}
	if err := c.begin(ctx, name, folder, " ", id); err != nil {
		return mail.Message{}, err
	}
	i := c.index(folder, id)
	if i < 0 {
		return mail.Message{}, &mail.Error{Code: "message-not-found", Message: "Message not found"}
	}
	if seen {
		c.boxes[folder][i].Seen = true
	}
	return c.boxes[folder][i], nil
}

func (c *Client) each(folder string, ids []string, fn func(i int)) error {
	var partial mail.PartialError
	for _, id := range ids {
		if i := c.index(folder, id); i >= 0 {
			fn(i)
		} else {
			partial.Items = append(partial.Items, notFound(id))
		}
	}
	if partial.Items != nil {
		return &partial
	}
	return nil
}

func (c *Client) SetFlag(ctx context.Context, folder string, ids []string, flag mail.Flag, on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(ctx, "SetFlag", folder, " ", ids, " ", flag, " ", on); err != nil {
		return err
	}
	return c.each(folder, ids, func(i int) {
		if flag == mail.Seen {
			c.boxes[folder][i].Seen = on
		} else {
			c.boxes[folder][i].Flagged = on
		}
	})
}

func (c *Client) Move(ctx context.Context, from, to string, ids []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(ctx, "Move", from, " ", to, " ", ids); err != nil {
		return err
	}
	return c.each(from, ids, func(i int) {
		m := c.boxes[from][i]
		c.boxes[from] = slices.Delete(c.boxes[from], i, i+1)
		c.add(to, m) // a new ID, like a real server
	})
}

func (c *Client) DeleteForever(ctx context.Context, trash string, ids []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(ctx, "DeleteForever", trash, " ", ids); err != nil {
		return err
	}
	return c.each(trash, ids, func(i int) { c.boxes[trash] = slices.Delete(c.boxes[trash], i, i+1) })
}

func (c *Client) Attachments(ctx context.Context, folder, id string) ([]mail.Attachment, error) {
	m, err := c.Read(ctx, folder, id, false)
	return m.Attachments, err
}

func (c *Client) Download(ctx context.Context, folder, id string, parts []string, dir string) ([]mail.Attachment, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(ctx, "Download", folder, " ", id, " ", parts, " ", dir); err != nil {
		return nil, err
	}
	var out []mail.Attachment
	for _, p := range parts {
		out = append(out, mail.Attachment{ID: p, Path: dir + "/" + p})
	}
	return out, nil
}

func (c *Client) Template(ctx context.Context, kind mail.Kind, src mail.Source) (mail.Composed, error) {
	m, err := c.Read(ctx, src.Folder, src.ID, false)
	if err != nil {
		return mail.Composed{}, err
	}
	out := mail.Composed{Subject: "Re: " + m.Subject, To: m.From, Body: "> quoted\n"}
	switch kind {
	case mail.ReplyAll:
		out.Cc = m.Cc
	case mail.Forward:
		out.Subject, out.To = "Fwd: "+m.Subject, nil
	}
	return out, nil
}

func (c *Client) Check(ctx context.Context, d mail.Draft) (mail.Composed, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(ctx, "Check", d.To); err != nil {
		return mail.Composed{}, err
	}
	return mail.Composed{From: mail.Address{Email: "me@example.test"}, To: []mail.Address{{Email: d.To}}, Subject: d.Subject, Body: d.Body}, nil
}

func (c *Client) Send(ctx context.Context, d mail.Draft) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.begin(ctx, "Send", d.To); err != nil {
		return err
	}
	c.Sent = append(c.Sent, d)
	return nil
}

func (c *Client) Resume() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Calls = append(c.Calls, "Resume")
}
