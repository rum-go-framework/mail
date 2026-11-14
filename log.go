package mail

import (
	"context"
	"log/slog"
)

type logSender struct{ log *slog.Logger }

// NewLog returns a Sender that logs messages instead of sending them. It is
// for development and tests only: bodies usually carry login links or codes,
// so they must not end up in the logs of a real deployment. A nil logger
// means slog.Default().
func NewLog(l *slog.Logger) Sender {
	if l == nil {
		l = slog.Default()
	}
	return logSender{l}
}

func (s logSender) Send(ctx context.Context, m Message) error {
	if err := m.Validate(); err != nil {
		return err
	}
	names := make([]string, len(m.Attachments))
	for i, a := range m.Attachments {
		names[i] = a.Filename
	}
	s.log.InfoContext(ctx, "mail not sent (log backend)",
		"from", m.From, "to", m.To, "cc", m.Cc, "bcc", m.Bcc,
		"subject", m.Subject, "attachments", names,
		"text", m.Text, "html", m.HTML)
	return nil
}
