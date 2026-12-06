package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"time"
)

// TLSMode selects how the SMTP connection is secured.
type TLSMode int

const (
	// StartTLS upgrades a plain connection (typically port 587) and fails
	// if the server does not offer it. It is the zero value on purpose:
	// the default must be the safe one.
	StartTLS TLSMode = iota
	// ImplicitTLS speaks TLS from the first byte (typically port 465).
	ImplicitTLS
	// NoTLS sends in clear text, for local relays such as Mailpit. Auth is
	// refused in this mode.
	NoTLS
)

// SMTPConfig configures the SMTP backend.
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	TLS      TLSMode
	// From is used for messages that have none.
	From string
	// Timeout bounds the whole delivery when the context has no earlier
	// deadline. Defaults to 30s.
	Timeout time.Duration
	// TLSConfig overrides the TLS settings (e.g. custom roots). ServerName
	// defaults to Host.
	TLSConfig *tls.Config
}

type smtpSender struct{ cfg SMTPConfig }

// NewSMTP returns a Sender that delivers through an SMTP server using
// net/smtp. Each Send opens its own connection.
func NewSMTP(cfg SMTPConfig) Sender {
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	return smtpSender{cfg}
}

func (s smtpSender) Send(ctx context.Context, m Message) error {
	cfg := s.cfg
	if m.From == "" {
		m.From = cfg.From
	}
	if m.From == "" {
		return errors.New("mail: no sender: set Message.From or SMTPConfig.From")
	}
	p, err := m.parse()
	if err != nil {
		return err
	}
	switch cfg.TLS {
	case StartTLS, ImplicitTLS, NoTLS:
	default:
		// An unknown mode must never degrade to clear text.
		return fmt.Errorf("mail: unsupported TLS mode %d", cfg.TLS)
	}
	if cfg.Username != "" && cfg.TLS == NoTLS {
		// PLAIN would put the password on the wire in clear text.
		return errors.New("mail: SMTP auth requires TLS")
	}
	msg, err := build(m, p, time.Now())
	if err != nil {
		return err
	}
	var rcpts []string
	for _, l := range [][]*mail.Address{p.to, p.cc, p.bcc} {
		for _, a := range l {
			rcpts = append(rcpts, a.Address)
		}
	}
	return s.deliver(ctx, p.from.Address, rcpts, msg)
}

func (s smtpSender) deliver(ctx context.Context, from string, rcpts []string, msg []byte) error {
	cfg := s.cfg
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.TLSConfig != nil {
		tlsCfg = cfg.TLSConfig.Clone()
	}
	if tlsCfg.ServerName == "" {
		tlsCfg.ServerName = cfg.Host
	}

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	var d net.Dialer
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("mail: dial %s: %w", addr, err)
	}
	defer raw.Close()
	// net/smtp has no context support: cancellation closes the connection,
	// which unblocks whatever read or write is pending. The callback captures
	// raw, which is never reassigned, because it runs on another goroutine;
	// closing it also tears down any TLS layer above it.
	defer context.AfterFunc(ctx, func() { raw.Close() })()
	if dl, ok := ctx.Deadline(); ok {
		raw.SetDeadline(dl)
	}

	conn := raw
	if cfg.TLS == ImplicitTLS {
		conn = tls.Client(raw, tlsCfg)
	}
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return fmt.Errorf("mail: smtp handshake: %w", err)
	}
	defer c.Close()

	if cfg.TLS == StartTLS {
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("mail: starttls: %w", err)
		}
	}
	if cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)); err != nil {
			return fmt.Errorf("mail: auth: %w", err)
		}
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("mail: MAIL FROM: %w", err)
	}
	for _, r := range rcpts {
		if err := c.Rcpt(r); err != nil {
			return fmt.Errorf("mail: RCPT TO %s: %w", r, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("mail: write message: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: finish message: %w", err)
	}
	return c.Quit()
}
