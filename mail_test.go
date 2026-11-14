package mail

import (
	"bytes"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func mustBuild(t *testing.T, m Message) *mail.Message {
	t.Helper()
	p, err := m.parse()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := build(m, p, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v\n%s", err, raw)
	}
	return msg
}

func parts(t *testing.T, msg *mail.Message) (string, []*multipart.Part, [][]byte) {
	t.Helper()
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(mt, "multipart/") {
		return mt, nil, nil
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var ps []*multipart.Part
	var bodies [][]byte
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return mt, ps, bodies
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		ps, bodies = append(ps, p), append(bodies, b)
	}
}

func qp(t *testing.T, b []byte) string {
	t.Helper()
	d, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(b)))
	if err != nil {
		t.Fatal(err)
	}
	return string(d)
}

func TestBuildAlternative(t *testing.T) {
	msg := mustBuild(t, Message{
		From:    "Zoë <zoe@example.com>",
		To:      []string{"a@example.com", "B <b@example.com>"},
		Cc:      []string{"c@example.com"},
		Bcc:     []string{"secret@example.com"},
		ReplyTo: "r@example.com",
		Subject: "Ciào mondo",
		Text:    "ciao\nè fatto",
		HTML:    "<p>ciao è fatto</p>",
	})
	dec := new(mime.WordDecoder)
	if s, _ := dec.DecodeHeader(msg.Header.Get("Subject")); s != "Ciào mondo" {
		t.Errorf("subject = %q", s)
	}
	if strings.ContainsRune(msg.Header.Get("Subject"), 'à') {
		t.Error("subject not RFC 2047 encoded")
	}
	from, err := msg.Header.AddressList("From")
	if err != nil || from[0].Name != "Zoë" {
		t.Errorf("from = %v, %v", from, err)
	}
	if to, _ := msg.Header.AddressList("To"); len(to) != 2 {
		t.Errorf("to = %v", to)
	}
	if msg.Header.Get("Bcc") != "" {
		t.Error("Bcc leaked into headers")
	}
	if msg.Header.Get("Message-ID") == "" || msg.Header.Get("Date") == "" {
		t.Error("missing Message-ID/Date")
	}
	mt, ps, bodies := parts(t, msg)
	if mt != "multipart/alternative" || len(ps) != 2 {
		t.Fatalf("got %s with %d parts", mt, len(ps))
	}
	if ct := ps[0].Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("first part %s", ct)
	}
	if got := qp(t, bodies[0]); got != "ciao\r\nè fatto" {
		t.Errorf("text = %q", got)
	}
	if got := qp(t, bodies[1]); got != "<p>ciao è fatto</p>" {
		t.Errorf("html = %q", got)
	}
}

func TestBuildSinglePart(t *testing.T) {
	msg := mustBuild(t, Message{From: "a@x.io", To: []string{"b@x.io"}, Text: "hi"})
	mt, ps, _ := parts(t, msg)
	if mt != "text/plain" || ps != nil {
		t.Errorf("got %s", mt)
	}
}

func TestBuildAttachments(t *testing.T) {
	data := bytes.Repeat([]byte{0, 1, 2, 255}, 100)
	msg := mustBuild(t, Message{
		From: "a@x.io", To: []string{"b@x.io"}, Text: "t", HTML: "<b>h</b>",
		Attachments: []Attachment{{Filename: "résumé.pdf", ContentType: "application/pdf", Data: data}},
	})
	mt, ps, bodies := parts(t, msg)
	if mt != "multipart/mixed" || len(ps) != 2 {
		t.Fatalf("got %s with %d parts", mt, len(ps))
	}
	if ct := ps[0].Header.Get("Content-Type"); !strings.HasPrefix(ct, "multipart/alternative") {
		t.Errorf("first part %s", ct)
	}
	att := ps[1]
	if att.FileName() != "résumé.pdf" {
		t.Errorf("filename = %q", att.FileName())
	}
	if ct := att.Header.Get("Content-Type"); ct != "application/pdf" {
		t.Errorf("content type = %q", ct)
	}
	for _, l := range strings.Split(string(bodies[1]), "\r\n") {
		if len(l) > 76 {
			t.Fatalf("base64 line of %d chars", len(l))
		}
	}
	dec, err := io.ReadAll(base64Reader(bodies[1]))
	if err != nil || !bytes.Equal(dec, data) {
		t.Errorf("attachment round trip failed: %v", err)
	}
}

func TestHeaderInjection(t *testing.T) {
	ok := Message{From: "a@x.io", To: []string{"b@x.io"}, Text: "t"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	evil := "x\r\nBcc: victim@x.io"
	for name, mut := range map[string]func(*Message){
		"from":       func(m *Message) { m.From = "a@x.io" + evil },
		"to":         func(m *Message) { m.To = []string{"b@x.io" + evil} },
		"cc":         func(m *Message) { m.Cc = []string{evil} },
		"bcc":        func(m *Message) { m.Bcc = []string{evil} },
		"reply-to":   func(m *Message) { m.ReplyTo = evil },
		"subject":    func(m *Message) { m.Subject = evil },
		"subject-lf": func(m *Message) { m.Subject = "a\nb" },
		"filename":   func(m *Message) { m.Attachments = []Attachment{{Filename: evil}} },
		"ctype":      func(m *Message) { m.Attachments = []Attachment{{Filename: "f", ContentType: evil}} },
	} {
		m := ok
		mut(&m)
		if err := m.Validate(); err == nil {
			t.Errorf("%s: injection accepted", name)
		}
	}
}

func TestValidate(t *testing.T) {
	for name, m := range map[string]Message{
		"no recipients": {Text: "t"},
		"no body":       {To: []string{"b@x.io"}},
		"bad address":   {To: []string{"nope"}, Text: "t"},
	} {
		if m.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLogSender(t *testing.T) {
	var b bytes.Buffer
	s := NewLog(slog.New(slog.NewTextHandler(&b, nil)))
	if err := s.Send(t.Context(), Message{To: []string{"b@x.io"}, Subject: "hello", Text: "body"}); err != nil {
		t.Fatal(err)
	}
	if out := b.String(); !strings.Contains(out, "hello") || !strings.Contains(out, "b@x.io") {
		t.Errorf("log output: %s", out)
	}
	if err := s.Send(t.Context(), Message{}); err == nil {
		t.Error("invalid message accepted")
	}
}

func TestTemplates(t *testing.T) {
	fsys := fstest.MapFS{
		"hi.html":      {Data: []byte(`{{template "wrap" .}}{{define "wrap"}}<p>Hi {{.Name}}</p>{{end}}`)},
		"hi.txt":       {Data: []byte("Hi {{.Name}}\n")},
		"hi.subject":   {Data: []byte("Welcome {{.Name}}\n")},
		"textonly.txt": {Data: []byte("x")},
	}
	tpl, err := NewTemplates(fsys, nil)
	if err != nil {
		t.Fatal(err)
	}
	subj, text, html, err := tpl.Render("hi", map[string]string{"Name": "<Zoe>"})
	if err != nil {
		t.Fatal(err)
	}
	if subj != "Welcome <Zoe>" || text != "Hi <Zoe>\n" || html != "<p>Hi &lt;Zoe&gt;</p>" {
		t.Errorf("got %q %q %q", subj, text, html)
	}
	if _, text, html, err = tpl.Render("textonly", nil); err != nil || text != "x" || html != "" {
		t.Errorf("textonly: %q %q %v", text, html, err)
	}
	if _, _, _, err = tpl.Render("nope", nil); err == nil {
		t.Error("missing template accepted")
	}
	if _, err = NewTemplates(fstest.MapFS{"bad.html": {Data: []byte("{{")}}, nil); err == nil {
		t.Error("syntax error accepted")
	}
}
