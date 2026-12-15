// Package compose reads and writes the draft file that $EDITOR opens: a few
// header lines, an empty line, then the body.
package compose

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mailyazi/internal/config"
	"mailyazi/internal/mail"
)

// Dir is where drafts are kept until they are sent.
func Dir() string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		base = config.Expand("~/.local/state")
	}
	return filepath.Join(base, "mailyazi", "drafts")
}

// Text lays out a message for the editor.
func Text(m mail.Composed) string {
	body := m.Body
	if strings.TrimSpace(body) != "" {
		body = "\n\n" + body // room to write above the quote
	}
	return fmt.Sprintf("To: %s\nCc: %s\nBcc: %s\nSubject: %s\nAttach: \n\n%s",
		mail.JoinAddresses(m.To), mail.JoinAddresses(m.Cc), mail.JoinAddresses(m.Bcc), m.Subject, body)
}

// Create writes a new draft file that only the user can read.
func Create(dir string, kind mail.Kind, text string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, kind.String()+"-*.eml") // .eml: editors highlight it
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(text)
	return f.Name(), errors.Join(err, f.Close())
}

// Parse reads an edited draft. Source and Kind are filled in by the caller.
func Parse(text string) (mail.Draft, error) {
	var d mail.Draft
	text = strings.ReplaceAll(text, "\r\n", "\n")
	head, body, found := strings.Cut(text, "\n\n")
	if !found {
		head = strings.TrimRight(text, "\n")
	}
	last := ""
	for _, line := range strings.Split(head, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if line != strings.TrimLeft(line, " \t") && last != "" { // folded header
			key, value, ok = last, line, true
		}
		if !ok {
			return d, fmt.Errorf("%q is not a header: keep an empty line between the headers and the text", line)
		}
		value = strings.TrimSpace(value)
		last = strings.ToLower(strings.TrimSpace(key))
		switch last {
		case "to":
			d.To = join(d.To, value, ", ")
		case "cc":
			d.Cc = join(d.Cc, value, ", ")
		case "bcc":
			d.Bcc = join(d.Bcc, value, ", ")
		case "subject":
			d.Subject = join(d.Subject, value, " ")
		case "attach": // one path per line, the header may repeat
			if value != "" {
				path := config.Expand(value)
				if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
					return d, fmt.Errorf("cannot attach %s: no such file", value)
				}
				d.Attach = append(d.Attach, path)
			}
		default:
			return d, fmt.Errorf("unknown header %q: use To, Cc, Bcc, Subject or Attach", key)
		}
	}
	d.Body = strings.Trim(body, "\n") + "\n"
	if d.To == "" {
		// Without it, himalaya would fall back to the sender of the original.
		return d, errors.New("the To line is empty")
	}
	return d, nil
}

func join(a, b, sep string) string {
	if a == "" || b == "" {
		return a + b
	}
	return strings.TrimSuffix(a, ",") + sep + b
}

// Editor builds the $EDITOR command. The variable may hold arguments, such as
// "code --wait"; it is split at spaces and never given to a shell.
func Editor(path string) (*exec.Cmd, error) {
	argv := strings.Fields(os.Getenv("EDITOR"))
	if len(argv) == 0 {
		argv = []string{"vi"}
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return nil, fmt.Errorf("cannot find the editor %q: set $EDITOR", argv[0])
	}
	return exec.Command(argv[0], append(argv[1:], path)...), nil
}
