package compose

import (
	"os"
	"strings"
	"testing"

	"mailyazi/internal/mail"
)

func TestRoundTrip(t *testing.T) {
	text := Text(mail.Composed{To: []mail.Address{{Name: `Doe, "J"`, Email: "j@example.test"}, {Name: "علي", Email: "ali@example.test"}},
		Subject: "Re: مرحبا: hello", Body: "> quote\n"})
	d, err := Parse(strings.Replace(text, "\n\n\n\n> ", "\n\nMy answer\n\n> ", 1))
	if err != nil {
		t.Fatal(err)
	}
	if d.To != `"Doe, \"J\"" <j@example.test>, علي <ali@example.test>` || d.Subject != "Re: مرحبا: hello" || d.Body != "My answer\n\n> quote\n" || d.Cc != "" {
		t.Errorf("%+v", d)
	}
}

func TestParse(t *testing.T) {
	d, err := Parse("to: a@x.test,\n b@x.test\nSubject: s\n\nbody: not a header\n\nend\n")
	if err != nil || d.To != "a@x.test, b@x.test" || d.Body != "body: not a header\n\nend\n" {
		t.Errorf("%+v %v", d, err)
	}
	for _, bad := range []string{"", "To: \nSubject: x\n\nhi", "To: a@x.test\nhello there\n\nx", "To: a@x.test\nFrom: b\n\nx", "To: a@x.test\nAttach: /no/such\n\nx"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestCreateIsPrivate(t *testing.T) {
	path, err := Create(t.TempDir()+"/drafts", mail.Reply, "x")
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Error(info.Mode())
	}
}
