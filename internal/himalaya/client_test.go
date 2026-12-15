package himalaya

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mailyazi/internal/mail"
)

// script installs a stand-in for himalaya that logs its arguments.
func script(t *testing.T, body string) (*Client, func() string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	path := filepath.Join(dir, "himalaya")
	text := "#!/bin/sh\nprintf '[%s]' \"$@\" >> '" + log + "'\necho >> '" + log + "'\n" + body + "\n"
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	return New(Options{Command: path, Timeout: 5 * time.Second}), func() string { b, _ := os.ReadFile(log); return string(b) }
}

func TestLoginErrorStopsEverything(t *testing.T) {
	c, log := script(t, `sleep 0.1; echo '{"code":null,"error":"cannot open session","sources":["IMAP LOGIN failed: NO bad"]}'; exit 1`)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := c.Folders(context.Background()); !mail.IsKind(err, mail.Auth) {
				t.Errorf("got %v", err)
			}
		})
	}
	wg.Wait()
	if n := strings.Count(log(), "\n"); n != 1 {
		t.Fatalf("%d login attempts, want 1", n)
	}
	c.Resume()
	c.Folders(context.Background())
	if n := strings.Count(log(), "\n"); n != 2 {
		t.Fatalf("%d attempts after Resume, want 2", n)
	}
}

func TestErrorKinds(t *testing.T) {
	for out, auth := range map[string]bool{
		`{"code":"search-invalid","error":"Query refused: password login failed"}`:        false,
		`{"code":null,"error":"connect 127.0.0.1:1143","sources":["Connection refused"]}`: false,
		`{"code":null,"error":"IMAP AUTHENTICATE PLAIN failed: NO "}`:                     true,
		`{"code":null,"error":"SMTP","sources":["535 not accepted"]}`:                     true,
	} {
		if got := mail.IsKind(commandError([]byte(out), nil), mail.Auth); got != auth {
			t.Errorf("%s: auth = %v", out, got)
		}
	}
}

func TestTimeoutAndCancel(t *testing.T) {
	c, _ := script(t, "sleep 20")
	c.opt.Timeout = 100 * time.Millisecond
	start := time.Now()
	if _, err := c.Folders(context.Background()); !mail.IsKind(err, mail.Timeout) {
		t.Errorf("got %v", err)
	}
	c.opt.Timeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, err := c.Folders(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %v: the process was not killed", d)
	}
}

func TestOnlySendSends(t *testing.T) {
	c, log := script(t, `cat >/dev/null; echo '{"sent":true,"queued":false,"errors":[]}'`)
	ctx := context.Background()
	d := mail.Draft{Kind: mail.Reply, Source: mail.Source{Folder: "-f", ID: "-1"}, To: "-a@b.test", Subject: "--send"}
	c.Folders(ctx)
	c.Search(ctx, "-f", "--send", 50, "2")
	c.Read(ctx, "-f", "--send", true)
	c.Template(ctx, mail.Reply, d.Source)
	c.Check(ctx, d)
	if strings.Contains(strings.ReplaceAll(strings.ReplaceAll(log(), "[--][--send]", ""), "[--subject=--send]", ""), "send]") {
		t.Fatalf("something could send:\n%s", log())
	}
	if err := c.Send(ctx, d); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(log()), "\n")
	if last := lines[len(lines)-1]; !strings.HasSuffix(last, "[--send][--][-1]") {
		t.Errorf("send = %s", last)
	}
}
