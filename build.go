package mail

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"slices"
	"strings"
	"time"
)

// build serializes m as an RFC 5322 message. Bcc is deliberately absent from
// the headers; it only travels in the SMTP envelope.
func build(m Message, p parsed, now time.Time) ([]byte, error) {
	var b bytes.Buffer
	h := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }

	h("From", p.from.String())
	if len(p.to) > 0 {
		h("To", joinAddrs(p.to))
	}
	if len(p.cc) > 0 {
		h("Cc", joinAddrs(p.cc))
	}
	if p.replyTo != nil {
		h("Reply-To", p.replyTo.String())
	}
	h("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	h("Date", now.Format(time.RFC1123Z))
	id, err := messageID(p.from.Address)
	if err != nil {
		return nil, err
	}
	h("Message-ID", id)
	h("MIME-Version", "1.0")

	if len(m.Attachments) == 0 {
		err = writeBody(&b, m)
	} else {
		err = writeMixed(&b, m)
	}
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func joinAddrs(as []*mail.Address) string {
	s := make([]string, len(as))
	for i, a := range as {
		s[i] = a.String()
	}
	return strings.Join(s, ", ")
}

func messageID(from string) (string, error) {
	r := make([]byte, 16)
	if _, err := rand.Read(r); err != nil {
		return "", err
	}
	domain := "localhost"
	if _, d, ok := strings.Cut(from, "@"); ok {
		domain = d
	}
	return fmt.Sprintf("<%s@%s>", hex.EncodeToString(r), domain), nil
}

// bodyPart renders the text/HTML pair: a single part when only one is set,
// multipart/alternative otherwise.
func bodyPart(m Message) (textproto.MIMEHeader, []byte, error) {
	if m.Text == "" || m.HTML == "" {
		ct, body := "text/plain", m.Text
		if m.Text == "" {
			ct, body = "text/html", m.HTML
		}
		var b bytes.Buffer
		err := writeQP(&b, body)
		return textproto.MIMEHeader{
			"Content-Type":              {ct + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		}, b.Bytes(), err
	}
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	// RFC 2046: the last alternative is the preferred one, so HTML goes last.
	for _, part := range []struct{ ct, body string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		pw, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.ct + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, nil, err
		}
		if err := writeQP(pw, part.body); err != nil {
			return nil, nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, nil, err
	}
	return textproto.MIMEHeader{"Content-Type": {"multipart/alternative; boundary=" + mw.Boundary()}}, b.Bytes(), nil
}

func writeBody(w io.Writer, m Message) error {
	hdr, body, err := bodyPart(m)
	if err != nil {
		return err
	}
	for _, k := range slices.Sorted(maps.Keys(hdr)) {
		fmt.Fprintf(w, "%s: %s\r\n", k, hdr[k][0])
	}
	io.WriteString(w, "\r\n")
	_, err = w.Write(body)
	return err
}

func writeMixed(w io.Writer, m Message) error {
	hdr, body, err := bodyPart(m)
	if err != nil {
		return err
	}
	mw := multipart.NewWriter(w)
	fmt.Fprintf(w, "Content-Type: multipart/mixed; boundary=%s\r\n\r\n", mw.Boundary())
	pw, err := mw.CreatePart(hdr)
	if err != nil {
		return err
	}
	if _, err := pw.Write(body); err != nil {
		return err
	}
	for _, a := range m.Attachments {
		mt := mime.FormatMediaType(cmp.Or(a.ContentType, "application/octet-stream"), nil)
		if mt == "" {
			return fmt.Errorf("mail: attachment %q: invalid content type %q", a.Filename, a.ContentType)
		}
		pw, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {mt},
			"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": a.Filename})},
			"Content-Transfer-Encoding": {"base64"},
		})
		if err != nil {
			return err
		}
		if err := writeBase64(pw, a.Data); err != nil {
			return err
		}
	}
	return mw.Close()
}

func writeQP(w io.Writer, s string) error {
	qw := quotedprintable.NewWriter(w)
	if _, err := qw.Write([]byte(s)); err != nil {
		return err
	}
	return qw.Close()
}

// writeBase64 wraps at 76 columns as RFC 2045 requires.
func writeBase64(w io.Writer, data []byte) error {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		if _, err := io.WriteString(w, enc[:76]+"\r\n"); err != nil {
			return err
		}
		enc = enc[76:]
	}
	_, err := io.WriteString(w, enc+"\r\n")
	return err
}
