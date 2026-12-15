// Package sample creates a Maildir with made-up emails and a himalaya config
// that uses it, so that nobody has to develop against a real mailbox.
package sample

import (
	"encoding/base64"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const boundary = "sample-boundary"

type email struct {
	from, subject, contentType, body string
	folder                           string // "" is the inbox
	flags                            string // Maildir letters: S seen, F flagged
}

func multipart(parts ...string) string {
	return "--" + boundary + "\r\n" + strings.Join(parts, "\r\n--"+boundary+"\r\n") + "\r\n--" + boundary + "--\r\n"
}

func attachment(name, content string) string {
	return "Content-Type: application/octet-stream\r\nContent-Transfer-Encoding: base64\r\n" +
		"Content-Disposition: attachment; filename=\"" + name + "\"\r\n\r\n" +
		base64.StdEncoding.EncodeToString([]byte(content))
}

const (
	plain = "text/plain; charset=utf-8"
	html  = "text/html; charset=utf-8"
	mixed = `multipart/mixed; boundary="` + boundary + `"`
	alt   = `multipart/alternative; boundary="` + boundary + `"`
)

func emails() []email {
	list := []email{
		{from: "Lina Haddad <lina@example.test>", subject: "Plain text hello", contentType: plain,
			body: "Hi,\r\n\r\nThis email only has plain text.\r\n\r\nLina\r\n"},
		{from: "Example Shop <shop@example.test>", subject: "Your weekly offers (HTML)", contentType: html,
			body: `<html><body><h1>Offers</h1><p>Three things for <b>you</b>:</p><ul><li>Tea</li><li>Coffee</li><li>Maps</li></ul>` +
				`<p><a href="https://example.test/offers">See all</a></p><img src="http://127.0.0.1:9/track.png" alt="banner"></body></html>`},
		{from: "ليلى منصور <layla@example.test>", subject: "اجتماع الفريق يوم الأحد", contentType: plain, flags: "F",
			body: "مرحبا،\r\n\r\nموعد الاجتماع يوم الأحد الساعة العاشرة صباحا.\r\n\r\nشكرا\r\nليلى\r\n"},
		{from: "سامي Sami <sami@example.test>", subject: "تحديث project status لهذا الأسبوع", contentType: alt,
			body: multipart("Content-Type: "+plain+"\r\n\r\nحالة المشروع: the build is green.\r\n",
				"Content-Type: "+html+"\r\n\r\n<div dir=\"rtl\"><p>حالة المشروع: <b>the build is green</b>.</p></div>")},
		{from: "Omar Files <omar@example.test>", subject: "Report attached", contentType: mixed,
			body: multipart("Content-Type: "+plain+"\r\n\r\nThe report is attached, twice.\r\n",
				attachment("report.txt", "made-up report\n"), attachment("../../escape.txt", "must stay inside\n"),
				attachment("-rf.txt", "a hyphen\n"))},
		{from: "Verbose Vera <vera@example.test>", contentType: plain, flags: "S", body: "Short body, long subject.\r\n",
			subject: strings.Repeat("A very long subject that keeps going and going, و نص عربي طويل ", 8)},
		{from: "\x1b[31mMallory\x1b[0m <mallory@example.test>", subject: "Escape \x1b]0;owned\x07 test photo‮gpj.exe", contentType: plain,
			body: "\x1b[2J\x1b[31mred?\x1b[0m \x1b]52;c;aGFjaw==\x07done\r\n"},
		{from: "Old Friend <friend@example.test>", subject: "Already in the trash", contentType: plain, folder: "Trash", flags: "S", body: "Bye\r\n"},
		{from: "Me <me@example.test>", subject: "Something I sent", contentType: plain, folder: "Sent", flags: "S", body: "Sent text\r\n"},
	}
	for i := 1; i <= 60; i++ { // enough for a second page
		list = append(list, email{from: fmt.Sprintf("Newsletter %02d <news%d@example.test>", i, i),
			subject: fmt.Sprintf("Newsletter number %d", i), contentType: plain, flags: "S", body: fmt.Sprintf("Issue %d\r\n", i)})
	}
	return list
}

// Create fills dir, which must not exist yet, and returns the config path.
func Create(dir string, now time.Time) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	root := filepath.Join(dir, "Mail")
	for _, f := range []string{"", "Archive", "Drafts", "Sent", "Trash", "Work", "فواتير"} {
		for _, sub := range []string{"cur", "new", "tmp"} {
			if err := os.MkdirAll(filepath.Join(root, f, sub), 0o700); err != nil {
				return "", err
			}
		}
	}
	for i, e := range emails() {
		from := e.from
		if at := strings.LastIndex(from, " <"); at > 0 {
			from = mime.BEncoding.Encode("utf-8", from[:at]) + from[at:]
		}
		raw := fmt.Sprintf("From: %s\r\nTo: Me <me@example.test>\r\nCc: Team <team@example.test>\r\nSubject: %s\r\nDate: %s\r\n"+
			"Message-ID: <sample-%d@example.test>\r\nMIME-Version: 1.0\r\nContent-Type: %s\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s",
			from, mime.BEncoding.Encode("utf-8", e.subject), now.Add(-time.Duration(i)*7*time.Hour).Format(time.RFC1123Z), i, e.contentType, e.body)
		if strings.HasPrefix(e.contentType, "multipart") {
			raw = strings.Replace(raw, "Content-Transfer-Encoding: 8bit\r\n", "", 1)
		}
		path := filepath.Join(root, e.folder, "cur", fmt.Sprintf("%d.sample.host:2,%s", 1000+i, e.flags))
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			return "", err
		}
	}
	config := filepath.Join(dir, "himalaya.toml")
	text := fmt.Sprintf("[accounts.sample]\ndefault = true\nemail = \"me@example.test\"\ndisplay-name = \"Me\"\nmaildir.root = %q\n"+
		"mailbox.alias.trash = \"Trash\"\nmailbox.alias.sent = \"Sent\"\nmailbox.alias.drafts = \"Drafts\"\n", root)
	return config, os.WriteFile(config, []byte(text), 0o600)
}
