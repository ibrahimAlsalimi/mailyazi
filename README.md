# mailyazi

A terminal email browser that feels like [yazi](https://github.com/sxyazi/yazi).
All mail access goes through [himalaya](https://github.com/pimalaya/himalaya) v3:
mailyazi contains no IMAP or SMTP code and never sees your password.

## Install

You need Go 1.27 or newer and a working himalaya v3 account. Optional:
`hglow` (HTML emails), `w3m` (used when hglow is missing).

```sh
cd ~/Projects/apps/mailyazi
go install .                          # puts mailyazi in ~/go/bin
export PATH="$PATH:$HOME/go/bin"      # in ~/.zshrc, if it is not there yet
mailyazi
```

| Option | Meaning |
|---|---|
| `-c FILE` | himalaya config file |
| `-a NAME` | himalaya account |
| `-config FILE` | mailyazi settings file |
| `-print-config` | print the default settings |

## Try it without your mailbox

```sh
go run ./cmd/samplemail /tmp/sample-mail
mailyazi -c /tmp/sample-mail/himalaya.toml
```

This creates made-up emails: HTML, plain text, Arabic, attachments, hostile
escape sequences, a very long subject. The sample account cannot send.

## Keys

| Key | Action |
|---|---|
| `j` `k`, arrows | move (scrolls when the preview has the focus) |
| `g` `G`, `Ctrl+u` `Ctrl+d` | top, bottom, half a page |
| `h` `l`, left, right | change column |
| `Enter` | open the folder or the email |
| `Space` / `Esc` | select / clear the error, the selection, then the search |
| `/` `r` `n` | search, refresh, load more |
| `u` `s` | read or unread, star |
| `m` `d` | move to a folder, move to the trash |
| `a` | attachments: `Space` selects, `Enter` downloads |
| `c` `R` `A` `F` | compose, reply, reply to all, forward |
| `?` `q` | help, quit |

In the trash, `d` deletes for good and needs a capital `Y`.

Search uses himalaya's query language: `from:ann is:unread "weekly sync"`,
`subject:invoice date:2026-11..`. `has:attachment` does not work over IMAP.

In Kitty the shortcuts also work while an Arabic keyboard layout is active.

## Settings

```sh
mkdir -p ~/.config/mailyazi
mailyazi -print-config > ~/.config/mailyazi/config.toml
```

Every line is optional, and a mistake in the file is reported at start. If
folders open slowly, try `attachment_marks = false` first.

## Writing emails

`$EDITOR` opens a draft with `To`, `Cc`, `Bcc`, `Subject` and `Attach` lines,
an empty line, then the text. Repeat `Attach:` for several files. Save and quit
to see the final message; only `y` on that screen sends it. Quitting without
changes discards the draft.

Drafts live in `~/.local/state/mailyazi/drafts` (readable only by you). A draft
is deleted once sent, and kept if you answer `n` or if sending fails.

## First run with Proton Mail Bridge: a safe checklist

Bridge has not been tested. Try in this order, on an email you do not need:

1. Folders and dates look right, and `n` loads older emails.
2. `s` twice, then `u` twice. Compare with the Proton web app.
3. `m` to another folder and back.
4. `d`, then find the email in the trash.
5. `c` to yourself.

## Known limits

- Not tested with Bridge: speed, login errors, "All Mail", labels.
- You write plain text only. Forwarding an HTML email quotes it as text.
- The confirmation screen does not show a signature set in himalaya's config.
- New mail does not appear by itself: press `r`. A folder opened again after a
  minute reloads.
- If himalaya asks for a password in the terminal, it fails: use a password
  command or a keyring in its config.
- Kitty draws Arabic words right-to-left but does not reorder whole lines.
- himalaya cannot report a refused login with a code, so mailyazi recognises it
  from the error text.

## Structure

| Package | Role |
|---|---|
| `main.go` | options, start, clean-up |
| `internal/mail` | shared types and the `Client` interface |
| `internal/himalaya` | the real `Client`: runs himalaya, with limits and timeouts |
| `internal/mail/fake` | the fake `Client` for the UI tests |
| `internal/ui` | the interface, one file per feature |
| `internal/textsafe` | cleaning untrusted text, widths, cutting |
| `internal/viewer` | hglow, w3m, built-in HTML to text |
| `internal/compose` | the draft file and `$EDITOR` |
| `internal/config` | settings; `default.toml` holds every default |
| `internal/sample`, `cmd/samplemail` | the sample mailbox |

## Development

```sh
go vet ./...
go test -race ./...
```

The tests never touch your mailbox: they use the fake client, or the real
himalaya on a temporary sample Maildir.
