// Package mail holds the types shared by the whole program and the Client
// interface. The UI only knows this package, so it can run against the real
// himalaya command or against fake data.
package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Address struct {
	Name  string
	Email string
}

// Display is the short form shown in lists.
func (a Address) Display() string {
	if a.Name != "" {
		return a.Name
	}
	return a.Email
}

// Full is the long form, safe to parse back: odd names are quoted.
func (a Address) Full() string {
	if a.Name == "" {
		return a.Email
	}
	name := a.Name
	if strings.ContainsAny(name, "()<>[]:;@\\,.\"") {
		name = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
	}
	return name + " <" + a.Email + ">"
}

// JoinAddresses formats a list for a header line.
func JoinAddresses(list []Address) string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.Full()
	}
	return strings.Join(out, ", ")
}

type Folder struct {
	ID     string // what commands take; never shown
	Name   string // sanitised, for display
	Role   string // "inbox", "trash", ... or ""
	Total  *int   // nil when unknown
	Unread *int
}

type Envelope struct {
	ID            string // only valid inside its folder
	Subject       string
	From, To      []Address
	Date          time.Time // zero when unknown
	Seen          bool
	Flagged       bool
	Answered      bool
	HasAttachment bool
}

type Page struct {
	Envelopes []Envelope
	Next      string // token for the next page, "" at the end
	Warning   error  // some emails could not be listed
}

type Message struct {
	Envelope
	Cc          []Address
	Text, HTML  *string // nil when the email has no such part
	Attachments []Attachment
}

type Attachment struct {
	ID       string
	Filename string
	Mime     string
	Size     int64
	Path     string // set after a download
}

type Flag string

const (
	Seen    Flag = "seen"
	Flagged Flag = "flagged"
)

type Kind int

const (
	New Kind = iota
	Reply
	ReplyAll
	Forward
)

func (k Kind) String() string {
	return [...]string{"message", "reply", "reply-all", "forward"}[k]
}

// Source names the email that a reply or a forward starts from.
type Source struct {
	Folder, ID string
	Headline   string // line placed before the quoted text
}

// Draft is what the user wrote. Address fields are raw header values.
type Draft struct {
	Kind        Kind
	Source      Source
	To, Cc, Bcc string
	Subject     string
	Body        string
	Attach      []string
}

// Composed is a message as himalaya understands it.
type Composed struct {
	From        Address
	To, Cc, Bcc []Address
	Subject     string
	Body        string
	Attachments []Attachment
}

// Client is every mail operation the UI needs. All calls block, so the UI
// runs them in the background. Implementations must be safe for concurrent use.
type Client interface {
	Folders(ctx context.Context) ([]Folder, error)
	// Search lists a folder newest first. An empty query lists everything.
	// token is "" for the first page, else the Next of the previous page.
	Search(ctx context.Context, folder, query string, pageSize int, token string) (Page, error)
	Read(ctx context.Context, folder, id string, markSeen bool) (Message, error)
	SetFlag(ctx context.Context, folder string, ids []string, flag Flag, on bool) error
	Move(ctx context.Context, from, to string, ids []string) error
	// DeleteForever must only be given the trash folder.
	DeleteForever(ctx context.Context, trash string, ids []string) error
	Attachments(ctx context.Context, folder, id string) ([]Attachment, error)
	Download(ctx context.Context, folder, id string, parts []string, dir string) ([]Attachment, error)
	// Template pre-fills a reply or a forward. It sends nothing.
	Template(ctx context.Context, kind Kind, src Source) (Composed, error)
	// Check builds the final message and returns it. It sends nothing.
	Check(ctx context.Context, d Draft) (Composed, error)
	// Send is the only method that sends. A *PartialError means that the
	// message DID go out but a later step failed: never send it again.
	Send(ctx context.Context, d Draft) error
	// Resume allows commands again after a login error stopped them.
	Resume()
}

type ErrorKind int

const (
	Other ErrorKind = iota
	Auth
	Timeout
	NotInstalled
)

// Error is a command that failed as a whole.
type Error struct {
	Kind    ErrorKind
	Code    string // himalaya's stable code, may be ""
	Message string
}

func (e *Error) Error() string { return e.Message }

func IsKind(err error, k ErrorKind) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == k
}

type ItemError struct{ ID, Code, Message string }

// PartialError is a command that worked for some items only (exit code 3).
type PartialError struct{ Items []ItemError }

func (e *PartialError) Error() string {
	switch len(e.Items) {
	case 0:
		return "partly failed"
	case 1:
		return "partly failed: " + e.Items[0].Message
	}
	return fmt.Sprintf("partly failed: %s (and %d more)", e.Items[0].Message, len(e.Items)-1)
}
