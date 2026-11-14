# mail

A small email interface for Go apps, with a stdlib-only core and heavy
provider SDKs kept in submodules. The app depends on `mail.Sender` and picks
a backend from its config.

```go
type Sender interface {
	Send(ctx context.Context, m mail.Message) error
}
```

## Backends

| Backend | Module | Notes |
|---|---|---|
| `mail.NewSMTP(cfg)` | `github.com/rum-go-framework/mail` | `net/smtp`, STARTTLS required by default |
| `mail.NewLog(logger)` | `github.com/rum-go-framework/mail` | dev/test: logs the message, sends nothing |
| `sendgrid.New(apiKey)` | `github.com/rum-go-framework/mail/sendgrid` | official SendGrid SDK |

SMTP: `TLS` is `StartTLS` (default, fails if the server does not offer it),
`ImplicitTLS` (port 465) or `NoTLS` (local relays like Mailpit; credentials
are refused in this mode, so PLAIN auth never travels in clear text).
Messages are built as MIME `multipart/alternative` (+ `multipart/mixed` with
attachments), non-ASCII headers are RFC 2047 encoded, and CR/LF in any header
field (addresses, subject, reply-to, attachment name/type) is rejected.
`Message.Validate` exposes the same checks to every backend.

```go
var s mail.Sender = mail.NewSMTP(mail.SMTPConfig{
	Host: "smtp.example.com", Port: 587, Username: "u", Password: "p",
	From: "App <noreply@example.com>",
})
err := s.Send(ctx, mail.Message{To: []string{"zoe@example.com"}, Subject: "Hi", Text: "Hello"})
```

## Templates

The app supplies the files; `name.html` (html/template), `name.txt` and the
optional `name.subject` (text/template) form one email. Files of a kind share
one set, so layouts via `{{define}}` work.

```go
//go:embed templates
var files embed.FS

sub, _ := fs.Sub(files, "templates")
tpl, err := mail.NewTemplates(sub, nil)
subject, text, html, err := tpl.Render("welcome", data)
err = s.Send(ctx, mail.Message{To: to, Subject: subject, Text: text, HTML: html})
```

Domain-specific mails (password reset content etc.) stay in the app.

## Local development

The `sendgrid` submodule requires `mail v0.0.0`; resolve it with a `go.work`
that uses both `./mail` and `./mail/sendgrid`.

## License

See LICENSE.
