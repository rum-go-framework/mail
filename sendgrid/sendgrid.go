// Package sendgrid is a mail.Sender backed by the SendGrid v3 API. It lives
// in its own module so that only apps using SendGrid pull in its SDK.
package sendgrid

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	stdmail "net/mail"

	"github.com/rum-go-framework/mail"
	sg "github.com/sendgrid/sendgrid-go"
	sgmail "github.com/sendgrid/sendgrid-go/helpers/mail"
)

type sender struct {
	apiKey, host, from string
}

// Option configures the SendGrid sender.
type Option func(*sender)

// WithHost points the client at another API host, e.g. SendGrid's EU
// endpoint or a test server. It defaults to https://api.sendgrid.com.
func WithHost(url string) Option { return func(s *sender) { s.host = url } }

// WithFrom sets the sender for messages that have none.
func WithFrom(from string) Option { return func(s *sender) { s.from = from } }

// New returns a mail.Sender that delivers through SendGrid.
func New(apiKey string, opts ...Option) mail.Sender {
	s := &sender{apiKey: apiKey}
	for _, o := range opts {
		o(s)
	}
	return s
}

func (s *sender) Send(ctx context.Context, m mail.Message) error {
	if s.apiKey == "" {
		return fmt.Errorf("sendgrid: API key is not configured")
	}
	if m.From == "" {
		m.From = s.from
	}
	if m.From == "" {
		return fmt.Errorf("sendgrid: no sender: set Message.From or WithFrom")
	}
	v3, err := toV3(m)
	if err != nil {
		return err
	}
	// The SDK client keeps the request body in itself, so it is not safe to
	// share between concurrent Sends.
	client := sg.NewSendClient(s.apiKey)
	if s.host != "" {
		client.BaseURL = s.host + "/v3/mail/send"
	}
	resp, err := client.SendWithContext(ctx, v3)
	if err != nil {
		return fmt.Errorf("sendgrid: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("sendgrid: status %d: %s", resp.StatusCode, resp.Body)
	}
	return nil
}

// toV3 maps m onto SendGrid's request. Text must precede HTML in the content
// list or the API rejects the request.
func toV3(m mail.Message) (*sgmail.SGMailV3, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	// The API rejects these with an opaque 400; fail locally instead.
	if len(m.To) == 0 {
		return nil, errors.New("sendgrid: no To recipient")
	}
	if m.Subject == "" {
		return nil, errors.New("sendgrid: empty subject")
	}
	from, err := email(m.From)
	if err != nil {
		return nil, err
	}
	v3 := sgmail.NewV3Mail().SetFrom(from)
	v3.Subject = m.Subject

	p := sgmail.NewPersonalization()
	for _, l := range []struct {
		in  []string
		add func(...*sgmail.Email)
	}{{m.To, p.AddTos}, {m.Cc, p.AddCCs}, {m.Bcc, p.AddBCCs}} {
		for _, a := range l.in {
			e, err := email(a)
			if err != nil {
				return nil, err
			}
			l.add(e)
		}
	}
	v3.AddPersonalizations(p)

	if m.ReplyTo != "" {
		r, err := email(m.ReplyTo)
		if err != nil {
			return nil, err
		}
		v3.SetReplyTo(r)
	}
	if m.Text != "" {
		v3.AddContent(sgmail.NewContent("text/plain", m.Text))
	}
	if m.HTML != "" {
		v3.AddContent(sgmail.NewContent("text/html", m.HTML))
	}
	for _, a := range m.Attachments {
		ct := a.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		v3.AddAttachment(sgmail.NewAttachment().
			SetContent(base64.StdEncoding.EncodeToString(a.Data)).
			SetType(ct).SetFilename(a.Filename).SetDisposition("attachment"))
	}
	return v3, nil
}

func email(s string) (*sgmail.Email, error) {
	a, err := stdmail.ParseAddress(s)
	if err != nil {
		return nil, fmt.Errorf("sendgrid: %w", err)
	}
	return sgmail.NewEmail(a.Name, a.Address), nil
}
