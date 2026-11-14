// Package mail defines a small interface for sending email, plus the
// backends and helpers that need nothing beyond the standard library.
// Backends with heavy SDKs live in submodules (see mail/sendgrid).
package mail

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
)

// Message is a single outgoing email. At least one recipient and one of
// Text or HTML are required; when both bodies are set they are sent as
// alternatives.
type Message struct {
	// From may be empty if the backend has a default sender.
	From        string
	To, Cc, Bcc []string
	ReplyTo     string
	Subject     string
	Text, HTML  string
	Attachments []Attachment
}

// Attachment is a file sent along with a Message.
type Attachment struct {
	Filename string
	// ContentType defaults to application/octet-stream.
	ContentType string
	Data        []byte
}

// Sender delivers a Message. Implementations must be safe for concurrent use.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// Validate reports whether m can be sent: it has recipients and a body, every
// address parses, and no header field contains CR or LF.
func (m Message) Validate() error {
	_, err := m.parse()
	return err
}

type parsed struct {
	from        *mail.Address
	to, cc, bcc []*mail.Address
	replyTo     *mail.Address
}

// parse rejects CR/LF before any address parsing so that a value can never
// smuggle extra headers (or a Bcc) into the serialized message.
func (m Message) parse() (p parsed, err error) {
	fields := append([]string{m.From, m.ReplyTo, m.Subject}, m.To...)
	fields = append(append(fields, m.Cc...), m.Bcc...)
	for _, a := range m.Attachments {
		fields = append(fields, a.Filename, a.ContentType)
	}
	for _, f := range fields {
		if strings.ContainsAny(f, "\r\n") {
			return p, errors.New("mail: header field contains CR or LF")
		}
	}
	if len(m.To)+len(m.Cc)+len(m.Bcc) == 0 {
		return p, errors.New("mail: no recipients")
	}
	if m.Text == "" && m.HTML == "" {
		return p, errors.New("mail: empty body")
	}
	if m.From != "" {
		if p.from, err = mail.ParseAddress(m.From); err != nil {
			return p, fmt.Errorf("mail: from: %w", err)
		}
	}
	if m.ReplyTo != "" {
		if p.replyTo, err = mail.ParseAddress(m.ReplyTo); err != nil {
			return p, fmt.Errorf("mail: reply-to: %w", err)
		}
	}
	for _, l := range []struct {
		name string
		in   []string
		out  *[]*mail.Address
	}{{"to", m.To, &p.to}, {"cc", m.Cc, &p.cc}, {"bcc", m.Bcc, &p.bcc}} {
		for _, s := range l.in {
			a, err := mail.ParseAddress(s)
			if err != nil {
				return p, fmt.Errorf("mail: %s: %w", l.name, err)
			}
			*l.out = append(*l.out, a)
		}
	}
	return p, nil
}
