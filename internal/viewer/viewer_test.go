package viewer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"mailyazi/internal/config"
)

func TestTempFileIsPrivateAndCleaned(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	os.Chmod(os.Getenv("XDG_RUNTIME_DIR"), 0o700)
	path, err := WriteTemp("<p>x")
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	Clean()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("file is still there")
	}
}

func TestRefusesSharedFolder(t *testing.T) {
	d := t.TempDir()
	os.Chmod(d, 0o755)
	t.Setenv("XDG_RUNTIME_DIR", d)
	if _, err := WriteTemp("secret"); err == nil {
		t.Error("wrote into a folder others can read")
	}
}

func TestStrip(t *testing.T) {
	got := Strip("<title>no</title><style>x{}</style><h1>Hi</h1><p>one\ntwo &amp; <b>مرحبا</b><br>three</p><script>bad()</script>")
	if want := "Hi\n\none two & مرحبا\nthree"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Every previewer that is installed here must leave remote content alone.
func TestPreviewMakesNoRequests(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	u := srv.URL
	source := `<link rel="stylesheet" href="` + u + `/a.css"><style>@import "` + u + `/b.css";</style><meta http-equiv="refresh" content="0;url=` + u + `/c">` +
		`<body background="` + u + `/d"><img src="` + u + `/e.png"><iframe src="` + u + `/f"></iframe><p>visible</p></body>`
	c, _ := config.Parse("")
	for _, argv := range c.Previewers {
		if Pick([][]string{argv}) == nil {
			t.Logf("%s is not installed: not tested", argv[0])
			continue
		}
		text, err := render(context.Background(), argv, source, 60)
		if err != nil || !strings.Contains(text, "visible") {
			t.Errorf("%s: %q %v", argv[0], text, err)
		}
	}
	if text := ToText(context.Background(), [][]string{{"not-installed-anywhere"}}, source, 60); text != "visible" {
		t.Errorf("fallback: %q", text)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d network requests", n)
	}
}
