// Package himalaya implements mail.Client by running the himalaya v3 command.
//
// Rules kept in this file, so that the rest of the program cannot break them:
//   - arguments go straight to the process, never through a shell
//   - at most two commands run at once, and only one until a login has worked
//   - every command has a timeout, and nothing is ever retried
//   - after a login error every command is refused until Resume is called
package himalaya

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sync/semaphore"

	"mailyazi/internal/mail"
	"mailyazi/internal/textsafe"
)

const (
	maxParallel = 2
	maxOutput   = 128 << 20
)

type Options struct {
	Command       string // default "himalaya"
	Config        string // himalaya -c, "" for its default
	Account       string // himalaya -a, "" for its default
	HasAttachment bool   // ask for accurate attachment marks
	Timeout       time.Duration
	SendTimeout   time.Duration
}

type Client struct {
	opt   Options
	slots *semaphore.Weighted

	mu      sync.Mutex // guards the two fields below
	proven  bool       // a command has succeeded, so the login works
	blocked error      // the login error that stopped everything
}

var _ mail.Client = (*Client)(nil)

func New(opt Options) *Client {
	if opt.Command == "" {
		opt.Command = "himalaya"
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 30 * time.Second
	}
	if opt.SendTimeout <= 0 {
		opt.SendTimeout = 2 * time.Minute
	}
	return &Client{opt: opt, slots: semaphore.NewWeighted(maxParallel)}
}

func (c *Client) Resume() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.blocked, c.proven = nil, false
}

func (c *Client) state() (weight int64, blocked error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proven {
		return 1, c.blocked
	}
	return maxParallel, c.blocked // takes every slot: runs alone
}

// run executes one command and decodes its JSON output into out. It returns a
// *mail.PartialError, with out filled, when himalaya exits with code 3.
func (c *Client) run(ctx context.Context, timeout time.Duration, stdin string, out any, args ...string) error {
	weight, blocked := c.state()
	if blocked != nil {
		return blocked
	}
	if err := c.slots.Acquire(ctx, weight); err != nil {
		return err
	}
	defer c.slots.Release(weight)
	if _, blocked = c.state(); blocked != nil { // changed while waiting
		return blocked
	}

	err := c.exec(ctx, timeout, stdin, out, args)

	var partial *mail.PartialError
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil || errors.As(err, &partial) {
		c.proven = true
	} else if mail.IsKind(err, mail.Auth) {
		c.blocked, c.proven = err, false
	}
	return err
}

func (c *Client) exec(parent context.Context, timeout time.Duration, stdin string, out any, args []string) error {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	var full []string
	if c.opt.Config != "" {
		full = append(full, "--config="+c.opt.Config)
	}
	if c.opt.Account != "" {
		full = append(full, "--account="+c.opt.Account)
	}
	full = append(append(full, "--json"), args...)

	cmd := exec.CommandContext(ctx, c.opt.Command, full...)
	stdout, stderr := &limited{max: maxOutput}, &limited{max: 64 << 10}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), stdout, stderr
	// Its own session: a password prompt cannot draw over the interface, and
	// cancelling kills helpers such as password commands too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second

	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case parent.Err() != nil:
		return parent.Err()
	case ctx.Err() != nil:
		return &mail.Error{Kind: mail.Timeout, Message: "himalaya gave no answer after " + timeout.String()}
	case errors.Is(err, exec.ErrNotFound):
		return &mail.Error{Kind: mail.NotInstalled, Message: c.opt.Command + " is not installed or not in PATH"}
	case stdout.full:
		return &mail.Error{Message: "himalaya's answer is too large to show"}
	case err != nil && !errors.As(err, &exit):
		return &mail.Error{Message: "cannot run himalaya: " + err.Error()}
	}

	code := cmd.ProcessState.ExitCode()
	if code != 0 && code != 3 {
		return commandError(stdout.Bytes(), stderr.Bytes())
	}
	if out != nil {
		if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
			return &mail.Error{Message: "cannot understand himalaya's answer: " + err.Error()}
		}
	}
	if code == 3 {
		var body struct{ Errors []jsonError }
		_ = json.Unmarshal(stdout.Bytes(), &body)
		partial := &mail.PartialError{}
		for _, e := range body.Errors {
			partial.Items = append(partial.Items, mail.ItemError{ID: e.ID, Code: e.Code, Message: e.text()})
		}
		return partial
	}
	return nil
}

// jsonError matches both the exit-1 object and the items of an errors list.
// JSON null leaves a string field empty, which is what we want.
type jsonError struct {
	ID      string
	Code    string
	Error   string
	Sources []string
}

func (e jsonError) text() string {
	return textsafe.Line(strings.Join(append([]string{e.Error}, e.Sources...), ": "))
}

// himalaya has no stable code for a refused login, so its text decides. Errors
// that do carry a code are something else, and may quote the user's own words.
var loginError = regexp.MustCompile(`(?i)\b(login|authenticat\w*|auth)\b.*(fail|reject|denied|invalid|error|\bno\b|\bbad\b)` +
	`|authenticationfailed|invalid credentials|bad username|no such user|too many login|password|keyring|\b535\b`)

func commandError(stdout, stderr []byte) error {
	var e jsonError
	if json.Unmarshal(stdout, &e) != nil || e.Error == "" {
		text := textsafe.Line(string(stderr))
		if text == "" {
			text = "himalaya failed without an explanation"
		}
		e = jsonError{Error: text}
	}
	err := &mail.Error{Code: e.Code, Message: e.text()}
	if e.Code == "" && loginError.MatchString(err.Message) {
		err.Kind = mail.Auth
	} else if strings.Contains(err.Message, "Connection refused") {
		err.Message += " (is Proton Mail Bridge running?)"
	}
	return err
}

// limited is a buffer that stops a runaway command from eating all memory.
type limited struct {
	bytes.Buffer
	max  int
	full bool
}

func (l *limited) Write(p []byte) (int, error) {
	if l.Len()+len(p) > l.max {
		l.full = true
		return 0, errors.New("too much output")
	}
	return l.Buffer.Write(p)
}
