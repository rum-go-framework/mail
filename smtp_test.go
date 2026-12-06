package mail

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

type capture struct {
	from, auth string
	rcpts      []string
	data       string
	sawTLS     bool
}

type fakeServer struct {
	addr    string
	roots   *x509.CertPool
	results chan capture
}

// startFake runs a one-shot SMTP server. implicit wraps the listener in TLS;
// otherwise STARTTLS is offered unless noStartTLS.
func startFake(t *testing.T, implicit, noStartTLS bool) *fakeServer {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	leaf, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	tlsCfg := &tls.Config{Certificates: []tls.Certificate{cert}}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s := &fakeServer{addr: ln.Addr().String(), roots: roots, results: make(chan capture, 1)}

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var c capture
		if implicit {
			conn = tls.Server(conn, tlsCfg)
			c.sawTLS = true
		}
		tp := textproto.NewConn(conn)
		say := func(f string, a ...any) { tp.PrintfLine(f, a...) }
		say("220 fake ESMTP")
		for {
			line, err := tp.ReadLine()
			if err != nil {
				return
			}
			cmd := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				say("250-fake")
				if !c.sawTLS && !noStartTLS {
					say("250-STARTTLS")
				}
				say("250 AUTH PLAIN")
			case cmd == "STARTTLS" && !noStartTLS:
				say("220 go ahead")
				conn = tls.Server(conn, tlsCfg)
				tp = textproto.NewConn(conn)
				c.sawTLS = true
			case strings.HasPrefix(cmd, "AUTH PLAIN "):
				raw, _ := base64.StdEncoding.DecodeString(line[len("AUTH PLAIN "):])
				c.auth = strings.ReplaceAll(string(raw), "\x00", "|")
				say("235 ok")
			case strings.HasPrefix(cmd, "MAIL FROM:"):
				c.from = strings.Trim(line[len("MAIL FROM:"):], "<>")
				say("250 ok")
			case strings.HasPrefix(cmd, "RCPT TO:"):
				c.rcpts = append(c.rcpts, strings.Trim(line[len("RCPT TO:"):], "<>"))
				say("250 ok")
			case cmd == "DATA":
				say("354 go")
				b, _ := tp.ReadDotBytes()
				c.data = string(b)
				say("250 queued")
			case cmd == "QUIT":
				say("221 bye")
				s.results <- c
				return
			default:
				say("500 what")
			}
		}
	}()
	return s
}

func (s *fakeServer) config(t *testing.T, mode TLSMode) SMTPConfig {
	host, port, _ := net.SplitHostPort(s.addr)
	var p int
	fmt.Sscan(port, &p)
	return SMTPConfig{Host: host, Port: p, TLS: mode, From: "app@example.com",
		TLSConfig: &tls.Config{RootCAs: s.roots}, Timeout: 5 * time.Second}
}

func (s *fakeServer) result(t *testing.T) capture {
	t.Helper()
	select {
	case c := <-s.results:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("server saw no completed delivery")
		return capture{}
	}
}

var testMsg = Message{To: []string{"to@example.com"}, Bcc: []string{"bcc@example.com"}, Subject: "s", Text: "hello"}

func TestSMTPStartTLSWithAuth(t *testing.T) {
	s := startFake(t, false, false)
	cfg := s.config(t, StartTLS)
	cfg.Username, cfg.Password = "u", "p"
	if err := NewSMTP(cfg).Send(t.Context(), testMsg); err != nil {
		t.Fatal(err)
	}
	c := s.result(t)
	if !c.sawTLS || c.auth != "|u|p" || c.from != "app@example.com" {
		t.Errorf("capture = %+v", c)
	}
	if len(c.rcpts) != 2 || c.rcpts[1] != "bcc@example.com" {
		t.Errorf("rcpts = %v", c.rcpts)
	}
	if !strings.Contains(c.data, "Subject: s") || strings.Contains(c.data, "bcc@example.com") {
		t.Errorf("data:\n%s", c.data)
	}
}

func TestSMTPImplicitTLS(t *testing.T) {
	s := startFake(t, true, false)
	if err := NewSMTP(s.config(t, ImplicitTLS)).Send(t.Context(), testMsg); err != nil {
		t.Fatal(err)
	}
	s.result(t)
}

func TestSMTPNoTLS(t *testing.T) {
	s := startFake(t, false, true)
	if err := NewSMTP(s.config(t, NoTLS)).Send(t.Context(), testMsg); err != nil {
		t.Fatal(err)
	}
	if c := s.result(t); c.sawTLS || c.auth != "" {
		t.Errorf("capture = %+v", c)
	}
}

func TestSMTPRefusals(t *testing.T) {
	s := startFake(t, false, true)
	// Server without STARTTLS must fail by default rather than downgrade.
	if err := NewSMTP(s.config(t, StartTLS)).Send(t.Context(), testMsg); err == nil {
		t.Error("sent without STARTTLS")
	}
	cfg := s.config(t, NoTLS)
	cfg.Username, cfg.Password = "u", "p"
	if err := NewSMTP(cfg).Send(t.Context(), testMsg); err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Errorf("auth over clear text: %v", err)
	}
	cfg.Username, cfg.From = "", ""
	if err := NewSMTP(cfg).Send(t.Context(), testMsg); err == nil {
		t.Error("sent without sender")
	}
}

func TestSMTPUnknownTLSMode(t *testing.T) {
	s := startFake(t, false, true)
	cfg := s.config(t, TLSMode(42))
	cfg.Username, cfg.Password = "u", "p"
	for _, user := range []string{"", "u"} {
		cfg.Username = user
		if err := NewSMTP(cfg).Send(t.Context(), testMsg); err == nil || !strings.Contains(err.Error(), "TLS mode") {
			t.Errorf("username %q: err = %v", user, err)
		}
	}
	select {
	case c := <-s.results:
		t.Errorf("message delivered: %+v", c)
	default:
	}
}

// A server that never answers forces the context timeout to fire the
// connection-closing callback while the implicit-TLS wrapper is in use.
func TestSMTPImplicitTLSTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			defer c.Close()
			io.Copy(io.Discard, c)
		}
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	var p int
	fmt.Sscan(port, &p)
	cfg := SMTPConfig{Host: host, Port: p, TLS: ImplicitTLS, From: "app@example.com", Timeout: 50 * time.Millisecond}
	if err := NewSMTP(cfg).Send(t.Context(), testMsg); err == nil {
		t.Error("send to a silent server succeeded")
	}
}
