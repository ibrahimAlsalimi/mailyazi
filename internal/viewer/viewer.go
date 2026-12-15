// Package viewer shows HTML: in an external pager on Enter, and as plain text
// in the preview. It never asks a program to load remote content.
package viewer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/html"
)

// Pick returns the first command that is installed, or nil.
func Pick(commands [][]string) []string {
	for _, c := range commands {
		if _, err := exec.LookPath(c[0]); err == nil {
			return c
		}
	}
	return nil
}

// dir is private to the user, and normally in memory ($XDG_RUNTIME_DIR).
func dir() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = filepath.Join(os.TempDir(), fmt.Sprintf("mailyazi-%d", os.Getuid()))
		if err := os.Mkdir(base, 0o700); err != nil && !os.IsExist(err) {
			return "", err
		}
	}
	// In a shared /tmp, somebody else could have made the folder first.
	info, err := os.Lstat(base)
	if err != nil {
		return "", err
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || !info.IsDir() || int(st.Uid) != os.Getuid() || info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%s is not a private folder", base)
	}
	return base, nil
}

// WriteTemp stores the HTML in a new file only the user can read (mode 0600).
func WriteTemp(text string) (string, error) {
	base, err := dir()
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(base, fmt.Sprintf("mailyazi-%d-*.html", os.Getpid()))
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(text)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// Clean removes this process's temp files, and those of crashed ones.
func Clean() {
	base, err := dir()
	if err != nil {
		return
	}
	files, _ := filepath.Glob(filepath.Join(base, "mailyazi-*-*.html"))
	for _, f := range files {
		pid, err := strconv.Atoi(strings.Split(filepath.Base(f), "-")[1])
		if err == nil && (pid == os.Getpid() || syscall.Kill(pid, 0) == syscall.ESRCH) {
			os.Remove(f)
		}
	}
}

// Command builds the pager command for a file.
func Command(argv []string, file string) *exec.Cmd {
	return exec.Command(argv[0], append(append([]string{}, argv[1:]...), file)...)
}

// ToText renders HTML for the preview, on pipes only: nothing goes to disk.
// The result is untrusted and still has to go through textsafe.
func ToText(ctx context.Context, commands [][]string, source string, width int) string {
	if argv := Pick(commands); argv != nil {
		if out, err := render(ctx, argv, source, width); err == nil {
			return out
		}
	}
	return Strip(source)
}

func render(ctx context.Context, argv []string, source string, width int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := make([]string, len(argv)-1)
	for i, a := range argv[1:] {
		args[i] = strings.ReplaceAll(a, "{width}", strconv.Itoa(width))
	}
	cmd := exec.CommandContext(ctx, argv[0], args...)
	cmd.Stdin = strings.NewReader(source)
	// No terminal: the program cannot query or draw on ours.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return string(out), err
}

// Strip is the last resort: the text of an HTML document without any layout.
func Strip(source string) string {
	var b strings.Builder
	skip := ""
	z := html.NewTokenizer(strings.NewReader(source))
	for {
		switch z.Next() {
		case html.ErrorToken:
			lines := strings.Split(b.String(), "\n")
			var out []string
			for _, l := range lines {
				l = strings.Join(strings.Fields(l), " ")
				if l != "" || len(out) > 0 && out[len(out)-1] != "" {
					out = append(out, l)
				}
			}
			return strings.TrimSpace(strings.Join(out, "\n"))
		case html.TextToken:
			if skip == "" {
				// Line breaks in the source are only spaces in HTML.
				b.WriteString(strings.NewReplacer("\n", " ", "\r", " ").Replace(string(z.Text())))
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "script", "style", "title":
				skip = string(name)
			case "br", "tr", "li", "div":
				b.WriteString("\n")
			case "p", "h1", "h2", "h3", "h4", "h5", "h6", "table", "ul", "ol", "blockquote":
				b.WriteString("\n\n")
			case "td", "th":
				b.WriteString("  ")
			}
		case html.EndTagToken:
			if name, _ := z.TagName(); string(name) == skip {
				skip = ""
			}
		}
	}
}
