# mail

Use `mail.Sender` to send transactional email from a Go app through SMTP or SendGrid. The core uses only the standard library, and the SendGrid SDK lives in a separate module. Use a separate queue or campaign system if you need background delivery, retries, or mailing-list management.

## Install

Requires Go 1.25 or later.

```sh
go get github.com/rum-go-framework/mail
```

Install the SendGrid backend separately.

```sh
go get github.com/rum-go-framework/mail/sendgrid
```

## Send an email over SMTP

Use your relay's host, port, and sender address. This example reads SMTP credentials from the environment and uses the default STARTTLS mode.

```go
package main

import (
	"context"
	"log"
	"os"

	"github.com/rum-go-framework/mail"
)

func main() {
	sender := mail.NewSMTP(mail.SMTPConfig{
		Host:     "smtp.example.com",
		Port:     587,
		Username: os.Getenv("SMTP_USERNAME"),
		Password: os.Getenv("SMTP_PASSWORD"),
		From:     "Billing <billing@example.com>",
	})

	if err := sender.Send(context.Background(), mail.Message{
		To:      []string{"zoe@example.com"},
		Subject: "Payment received",
		Text:    "Thanks for your payment. Your receipt is available in your account.",
	}); err != nil {
		log.Fatal(err)
	}
}
```

## Messages and senders

- `Sender` exposes `Send(ctx context.Context, m Message) error`. Check the returned error on every call. A successful SMTP or SendGrid call means the relay or API accepted the message for processing.
- `Message` needs at least one recipient across `To`, `Cc`, and `Bcc`, and at least one non-empty body in `Text` or `HTML`. When both bodies are present, they are sent as alternatives. Address fields accept one mailbox per string, optionally with a display name. `From` overrides the backend's default and `ReplyTo` is optional.
- `Attachment` takes a `Filename`, a `ContentType` (defaults to `application/octet-stream`), and raw bytes in `Data`. The sending backends encode the bytes for you.
- `Message.Validate() error` checks recipients, bodies, address syntax, and CR/LF in header fields, including attachment names and content types. It permits an empty `From` so the backend can supply one. Check `Send` for additional backend and delivery errors.

Reuse a `Sender` across goroutines. Keep the message's slices and attachment bytes unchanged until each call returns. The interface has no `Close` method.

## SMTP

`mail.NewSMTP(cfg mail.SMTPConfig) mail.Sender` opens and closes a fresh connection per send.

| Config field | Behavior |
| --- | --- |
| `Host`, `Port` | Set both explicitly. The TLS mode does not select a port. |
| `TLS` | `mail.StartTLS` is the zero value and requires a successful upgrade (typically port 587). `mail.ImplicitTLS` starts with TLS (typically port 465). `mail.NoTLS` is for cleartext local relays such as Mailpit. Any other value makes `Send` fail before connecting; it never falls back to cleartext. |
| `Username`, `Password` | A non-empty username enables SMTP PLAIN authentication. `mail.NoTLS` rejects a non-empty username before connecting. |
| `From` | Default sender address. Each send needs either this field or `Message.From`. |
| `Timeout` | A zero duration defaults to 30 seconds. The SMTP exchange uses this limit or the caller's earlier context deadline. Cancellation closes the connection and may surface as an I/O error. |
| `TLSConfig` | The default sets a minimum of TLS 1.2. A supplied `*tls.Config` replaces those settings and is cloned per send. An empty `ServerName` uses `Host`. Keep the supplied config immutable. |

SMTP omits `Bcc` from message headers and includes those recipients in the envelope. It uses MIME `multipart/alternative` for two bodies and wraps the body and attachments in `multipart/mixed`. Non-ASCII subjects and address display names are RFC 2047 encoded. Use bare media types such as `text/plain` for attachment content types. `Send` reports invalid attachment content types and SMTP failures such as a failed TLS upgrade, authentication failure, or rejected recipient.

## SendGrid

```go
package notifications

import (
	"context"
	"os"

	"github.com/rum-go-framework/mail"
	"github.com/rum-go-framework/mail/sendgrid"
)

func sendReceipt(ctx context.Context, recipient string) error {
	sender := sendgrid.New(os.Getenv("SENDGRID_API_KEY"),
		sendgrid.WithFrom("Billing <billing@example.com>"))
	return sender.Send(ctx, mail.Message{
		To:      []string{recipient},
		Subject: "Payment received",
		Text:    "Thanks for your payment. Your receipt is available in your account.",
	})
}
```

- `sendgrid.New(apiKey string, opts ...sendgrid.Option) mail.Sender` uses the v3 Mail Send API. Set a verified sender via `sendgrid.WithFrom(from string)` or `Message.From`. `Send` rejects an empty `To` or `Subject` locally, before calling the API, even though shared validation allows either to be absent. [SendGrid Mail Send requirements](https://www.twilio.com/docs/sendgrid/api-reference/mail-send/errors)
- `sendgrid.WithHost(url string)` defaults to `https://api.sendgrid.com` when omitted or given an empty string. Pass a base URL without a trailing slash or API path, such as `https://api.eu.sendgrid.com` for EU regional subusers. The backend appends `/v3/mail/send`. [SendGrid API endpoints](https://www.twilio.com/docs/sendgrid/api-reference/mail-send)
- `Send` passes the context to the HTTP request. Use a context deadline to bound the call. It returns an error for an empty API key, a missing sender, an empty `To` or `Subject`, validation or transport failures, and non-2xx responses. Non-2xx errors include the HTTP status code and response body.

## Templates

`mail.NewTemplates(fsys fs.FS, funcs map[string]any) (*mail.Templates, error)` parses application-owned templates from the root of `fsys`. For example, load files once at startup with `mail.NewTemplates(os.DirFS("templates"), nil)`. Use `fs.Sub` for a subdirectory of an `embed.FS`. The optional function map applies to both template sets.

For a template named `welcome`, provide `welcome.html` (using `html/template`), `welcome.txt` (using `text/template`), or both. For the example below, put `Hello, {{.Name}}!` in `welcome.txt`. The optional `welcome.subject` uses `text/template` and is trimmed after rendering. HTML files share one template set, and text and subject files share another, so `{{define}}` names are shared within each set.

```go
package notifications

import "github.com/rum-go-framework/mail"

func welcomeMessage(templates *mail.Templates, recipient, name string) (mail.Message, error) {
	subject, text, html, err := templates.Render("welcome", struct{ Name string }{name})
	if err != nil {
		return mail.Message{}, err
	}
	return mail.Message{
		To: []string{recipient}, Subject: subject, Text: text, HTML: html,
	}, nil
}
```

Reuse a `*mail.Templates` for concurrent renders. `Render(name string, data any) (subject, text, html string, err error)` returns an empty string for each missing part. If neither body template exists, check `errors.Is(err, mail.ErrTemplateNotFound)`. Handle parse and execution errors before sending. Supply a subject separately for SendGrid if the template has none.

## Anti-patterns

| Avoid | Use instead |
| --- | --- |
| Putting `"a@example.com, b@example.com"` in one recipient entry | Use `[]string{"a@example.com", "b@example.com"}` so each entry parses as a single mailbox. |
| Setting `mail.NoTLS` to get past a STARTTLS failure on an authenticated relay | Match the relay's port and TLS mode. Reserve `mail.NoTLS` for an unauthenticated local relay. |
| Using `mail.NewLog(nil)` with production password-reset or sign-in emails | Use a delivery backend. The log sender writes bodies and recipient addresses, including `Bcc`, to the configured logger. |

## Testing

`mail.NewLog(logger *slog.Logger) mail.Sender` validates messages and logs them at info level without sending. Passing `nil` uses `slog.Default()`. Use it for local development and tests with fixture data. To assert on messages directly, implement `mail.Sender` with a test double. For HTTP request assertions, pass an `httptest.Server` URL to `sendgrid.WithHost`.

## License

See [LICENSE](./LICENSE).
