package himalaya

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mailyazi/internal/mail"
	"mailyazi/internal/sample"
)

// These tests run the real himalaya on a temporary sample Maildir. The config
// they pass has no server and no sending backend at all.
func realClient(t *testing.T) (*Client, map[string]string) {
	t.Helper()
	if _, err := exec.LookPath("himalaya"); err != nil {
		t.Skip("himalaya is not installed")
	}
	config, err := sample.Create(filepath.Join(t.TempDir(), "s"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := New(Options{Config: config, HasAttachment: true})
	folders, err := c.Folders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, f := range folders {
		ids[f.Name] = f.ID
		if f.Role != "" {
			ids["role:"+f.Role] = f.ID
		}
	}
	return c, ids
}

func find(t *testing.T, c *Client, folder, query string) mail.Envelope {
	t.Helper()
	p, err := c.Search(context.Background(), folder, query, 50, "")
	if err != nil || len(p.Envelopes) != 1 {
		t.Fatalf("query %q: %d results, %v", query, len(p.Envelopes), err)
	}
	return p.Envelopes[0]
}

func TestRealListing(t *testing.T) {
	c, ids := realClient(t)
	if ids["role:trash"] == "" || ids["role:inbox"] == "" || ids["فواتير"] == "" {
		t.Fatalf("folders: %v", ids)
	}
	ctx := context.Background()
	p1, err := c.Search(ctx, ids["INBOX"], "", 50, "")
	if err != nil || len(p1.Envelopes) != 50 || p1.Next == "" {
		t.Fatalf("page 1: %d, next %q, %v", len(p1.Envelopes), p1.Next, err)
	}
	for i := 1; i < 50; i++ {
		if p1.Envelopes[i].Date.After(p1.Envelopes[i-1].Date) {
			t.Fatal("not newest first")
		}
	}
	p2, err := c.Search(ctx, ids["INBOX"], "", 50, p1.Next)
	if err != nil || len(p2.Envelopes) != 17 || p2.Next != "" {
		t.Fatalf("page 2: %d, next %q, %v", len(p2.Envelopes), p2.Next, err)
	}
	if e := find(t, c, ids["INBOX"], "from:omar@example.test"); !e.HasAttachment {
		t.Error("attachment mark missing")
	}
	e := find(t, c, ids["INBOX"], "from:mallory@example.test")
	if strings.ContainsAny(e.Subject+e.From[0].Name, "\x1b\x07‮") {
		t.Errorf("not sanitised: %q %q", e.From[0].Name, e.Subject)
	}
	if e := find(t, c, ids["INBOX"], "الفريق"); !e.Flagged {
		t.Error("star missing")
	}
}

func TestRealReadFlagMoveDelete(t *testing.T) {
	c, ids := realClient(t)
	ctx, inbox := context.Background(), ids["INBOX"]
	e := find(t, c, inbox, "from:lina@example.test")

	m, err := c.Read(ctx, inbox, e.ID, false)
	if err != nil || m.HTML != nil || m.Text == nil {
		t.Fatalf("read: %+v, %v", m, err)
	}
	if find(t, c, inbox, "from:lina@example.test").Seen {
		t.Fatal("a preview marked the email as read")
	}
	if _, err := c.Read(ctx, inbox, e.ID, true); err != nil || !find(t, c, inbox, "from:lina@example.test").Seen {
		t.Fatal("--seen did not mark the email", err)
	}
	if err := c.SetFlag(ctx, inbox, []string{e.ID}, mail.Seen, false); err != nil || find(t, c, inbox, "from:lina@example.test").Seen {
		t.Fatal("cannot mark unread", err)
	}
	err = c.SetFlag(ctx, inbox, []string{e.ID, "missing"}, mail.Flagged, true)
	if p, ok := err.(*mail.PartialError); !ok || len(p.Items) != 1 || p.Items[0].ID != "missing" {
		t.Fatalf("want a partial error, got %v", err)
	}
	if err := c.Move(ctx, inbox, ids["role:trash"], []string{e.ID}); err != nil {
		t.Fatal(err)
	}
	moved := find(t, c, ids["role:trash"], "from:lina@example.test")
	if moved.ID == e.ID {
		t.Log("the ID did not change; harmless")
	}
	if err := c.DeleteForever(ctx, ids["role:trash"], []string{moved.ID}); err != nil {
		t.Fatal(err)
	}
	if p, _ := c.Search(ctx, ids["role:trash"], "from:lina@example.test", 50, ""); len(p.Envelopes) != 0 {
		t.Fatal("still in the trash")
	}
}

func TestRealDownloadNeverOverwritesOrEscapes(t *testing.T) {
	c, ids := realClient(t)
	base := t.TempDir()
	dir := filepath.Join(base, "in", "Downloads")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "report.txt"), []byte("mine"), 0o644)
	e := find(t, c, ids["INBOX"], "from:omar@example.test")
	list, err := c.Attachments(context.Background(), ids["INBOX"], e.ID)
	if err != nil || len(list) != 3 {
		t.Fatalf("%v %v", list, err)
	}
	var parts []string
	for _, a := range list {
		parts = append(parts, a.ID)
	}
	for range 2 {
		done, err := c.Download(context.Background(), ids["INBOX"], e.ID, parts, dir)
		if err != nil || len(done) != 3 {
			t.Fatalf("%v %v", done, err)
		}
		for _, a := range done {
			if filepath.Dir(a.Path) != dir {
				t.Errorf("wrote outside the folder: %s", a.Path)
			}
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "report.txt")); string(b) != "mine" {
		t.Error("overwrote an existing file")
	}
	if files, _ := os.ReadDir(dir); len(files) != 7 {
		t.Errorf("%d files, want 7", len(files))
	}
}

func TestRealCompose(t *testing.T) {
	c, ids := realClient(t)
	ctx, inbox := context.Background(), ids["INBOX"]
	src := mail.Source{Folder: inbox, ID: find(t, c, inbox, "from:omar@example.test").ID, Headline: "Omar wrote:"}

	all, err := c.Template(ctx, mail.ReplyAll, src)
	if err != nil || len(all.To) != 1 || len(all.Cc) != 1 || !strings.Contains(all.Body, "> The report") || !strings.Contains(all.Body, "Omar wrote:") {
		t.Fatalf("reply all: %+v %v", all, err)
	}
	fwd, err := c.Template(ctx, mail.Forward, src)
	if err != nil || len(fwd.To) != 0 || len(fwd.Attachments) != 3 || !strings.HasPrefix(fwd.Subject, "Fwd:") {
		t.Fatalf("forward: %+v %v", fwd, err)
	}
	d := mail.Draft{Kind: mail.ReplyAll, Source: src, To: `"Doe, Jane" <jane@example.test>`, Subject: "-x", Body: "-- \nشكرا\n"}
	got, err := c.Check(ctx, d)
	if err != nil || len(got.To) != 1 || got.To[0].Name != "Doe, Jane" || len(got.Cc) != 0 || got.Subject != "-x" || got.Body != d.Body {
		t.Fatalf("check: %+v %v", got, err)
	}
	if err := c.Send(ctx, d); err == nil {
		t.Fatal("sending must fail: the sample account cannot send")
	}
}
