# mail

Use `mail.Sender` to send transactional email from a Go app through SMTP or
SendGrid. The core uses only the standard library, and the SendGrid SDK lives
in a separate module.

Use a separate queue or campaign system if you need background delivery,
retries, or mailing-list management.

## Install

Install the core module with Go 1.25 or later.

```sh
go get github.com/rum-go-framework/mail
```

Install the SendGrid backend separately.

```sh
go get github.com/rum-go-framework/mail/sendgrid
```

## Send an email over SMTP

Use your relay's host, port, and sender address. This example reads SMTP
credentials from the environment and uses the default STARTTLS mode.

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
		Text: "Thanks for your payment. " +
			"Your receipt is available in your account.",
	}); err != nil {
		log.Fatal(err)
	}
}
```

## Messages and senders

### Sender

The `Sender` interface exposes one method.

```go
type Sender interface {
	Send(ctx context.Context, m Message) error
}
```

Check the returned error on every call. A successful SMTP or SendGrid call
means the relay or API accepted the message for processing.

### Message

A message needs at least one recipient across `To`, `Cc`, and `Bcc`, and at
least one non-empty body in `Text` or `HTML`. When both bodies are present,
they are sent as alternatives.

Address fields accept one mailbox per string, optionally with a display name.
`From` overrides the backend's default and `ReplyTo` is optional.

### Attachment

An attachment takes a `Filename`, a `ContentType` (defaults to
`application/octet-stream`), and raw bytes in `Data`. The sending backends
encode the bytes for you.

### Message validation

Use `Message.Validate` to check a message.

```go
func (m Message) Validate() error
```

Validation checks recipients, bodies, address syntax, and CR/LF in header
fields, including attachment names and content types. It permits an empty
`From` so the backend can supply one.

Check `Send` for additional backend and delivery errors.

## SMTP

### NewSMTP

`mail.NewSMTP` creates a sender that opens and closes a fresh connection per
send.

```go
func NewSMTP(cfg SMTPConfig) Sender
```

- Set `Host` and `Port` explicitly. The TLS mode does not select a port.
- `From` is the default sender address. Each send needs either this field or
  `Message.From`.

### TLS and authentication

- `mail.StartTLS` is the zero value and requires a successful upgrade,
  typically on port 587.
- `mail.ImplicitTLS` starts with TLS, typically on port 465.
- `mail.NoTLS` is for cleartext local relays such as Mailpit.

Any other `TLS` value makes `Send` fail before connecting. It never falls
back to cleartext.

A non-empty `Username` enables SMTP PLAIN authentication with `Password`.
`mail.NoTLS` rejects a non-empty username before connecting.

By default, `TLSConfig` sets a minimum of TLS 1.2. A supplied `*tls.Config`
replaces those settings and is cloned per send. An empty `ServerName` uses
`Host`. Keep the supplied config immutable.

### Timeout and cancellation

A zero `Timeout` defaults to 30 seconds. The SMTP exchange uses this limit
or the caller's earlier context deadline. Cancellation closes the connection
and may surface as an I/O error.

### Message formatting

SMTP omits `Bcc` from message headers and includes those recipients in the
envelope. It uses MIME `multipart/alternative` for two bodies and wraps the
body and attachments in `multipart/mixed`.

Non-ASCII subjects and address display names are RFC 2047 encoded. Use bare
media types such as `text/plain` for attachment content types.

`Send` reports invalid attachment content types and SMTP failures such as a
failed TLS upgrade, authentication failure, or rejected recipient.

## SendGrid

This example reads the SendGrid API key from the environment and sets the
sender address for a payment receipt.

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
		Text: "Thanks for your payment. " +
			"Your receipt is available in your account.",
	})
}
```

### New

`sendgrid.New` creates a sender that uses the v3 Mail Send API.

```go
func New(apiKey string, opts ...Option) mail.Sender
```

### WithFrom

Set a verified sender via `sendgrid.WithFrom` or `Message.From`.

```go
func WithFrom(from string) Option
```

### WithHost

Use `sendgrid.WithHost` to set the base URL.

```go
func WithHost(url string) Option
```

The host defaults to `https://api.sendgrid.com` when the option is omitted
or given an empty string. Pass a base URL without a trailing slash or API
path, such as `https://api.eu.sendgrid.com` for EU regional subusers. The
backend appends `/v3/mail/send`.
[SendGrid API endpoints](https://www.twilio.com/docs/sendgrid/api-reference/mail-send)

### Request handling

`Send` passes the context to the HTTP request. Use a context deadline to
bound the call.

`Send` rejects an empty `To` or `Subject` locally, before calling the API.
Shared validation allows either to be absent.
[SendGrid Mail Send requirements](https://www.twilio.com/docs/sendgrid/api-reference/mail-send/errors)

It also returns an error for an empty API key, a missing sender, validation
or transport failures, and non-2xx responses. Non-2xx errors include the
HTTP status code and response body.

## Templates

### NewTemplates

`mail.NewTemplates` parses application-owned templates from the root of
`fsys`.

```go
func NewTemplates(fsys fs.FS, funcs map[string]any) (*Templates, error)
```

For example, load files once at startup with
`mail.NewTemplates(os.DirFS("templates"), nil)`. Use `fs.Sub` for a
subdirectory of an `embed.FS`. The optional function map applies to both
template sets.

### Template files

For a template named `welcome`, provide `welcome.html` (using
`html/template`), `welcome.txt` (using `text/template`), or both. The
optional `welcome.subject` uses `text/template` and is trimmed after
rendering.

HTML files share one template set, and text and subject files share another,
so `{{define}}` names are shared within each set.

### Render

`Render` returns an empty string for each missing part.

```go
func (t *Templates) Render(
	name string, data any,
) (subject, text, html string, err error)
```

For the example below, put `Hello, {{.Name}}!` in `welcome.txt`.

```go
package notifications

import "github.com/rum-go-framework/mail"

func welcomeMessage(
	templates *mail.Templates, recipient, name string,
) (mail.Message, error) {
	subject, text, html, err := templates.Render(
		"welcome", struct{ Name string }{name},
	)
	if err != nil {
		return mail.Message{}, err
	}
	return mail.Message{
		To:      []string{recipient},
		Subject: subject,
		Text:    text,
		HTML:    html,
	}, nil
}
```

If neither body template exists, check
`errors.Is(err, mail.ErrTemplateNotFound)`. Handle parse and execution
errors before sending. Supply a subject separately for SendGrid if the
template has none.

## Concurrency and lifecycle

Reuse a `Sender` across goroutines. Keep the message's slices and attachment
bytes unchanged until each call returns. The interface has no `Close`
method.

Reuse a `*mail.Templates` for concurrent renders.

## Anti-patterns

### Putting multiple addresses in one recipient entry

An entry like `"a@example.com, b@example.com"` must be split so each entry
parses as a single mailbox. Use `[]string{"a@example.com", "b@example.com"}`.

### Bypassing a STARTTLS failure with NoTLS on an authenticated relay

Match the relay's port and TLS mode. Reserve `mail.NoTLS` for an
unauthenticated local relay.

### Using the log sender for production password-reset or sign-in emails

Use a delivery backend for these emails. The log sender created by
`mail.NewLog(nil)` writes bodies and recipient addresses, including `Bcc`,
to the configured logger.

## Testing

### NewLog

`mail.NewLog` validates messages and logs them at info level without sending.

```go
func NewLog(l *slog.Logger) Sender
```

Passing `nil` uses `slog.Default()`. Use the log sender for local development
and tests with fixture data.

### Assertions

- To assert on messages directly, implement `mail.Sender` with a test double.
- For HTTP request assertions, pass an `httptest.Server` URL to
  `sendgrid.WithHost`.

## License

See [LICENSE](./LICENSE).
