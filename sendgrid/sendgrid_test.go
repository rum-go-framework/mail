package sendgrid

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rum-go-framework/mail"
)

func TestSend(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path != "/v3/mail/send" || r.Method != http.MethodPost {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	err := New("key", WithHost(srv.URL), WithFrom("App <app@example.com>")).Send(t.Context(), mail.Message{
		To: []string{"Zoe <zoe@example.com>"}, Cc: []string{"c@example.com"}, Bcc: []string{"b@example.com"},
		ReplyTo: "r@example.com", Subject: "hi", Text: "t", HTML: "<p>h</p>",
		Attachments: []mail.Attachment{{Filename: "a.txt", Data: []byte("data")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer key" {
		t.Errorf("auth = %q", auth)
	}
	if got["subject"] != "hi" {
		t.Errorf("subject = %v", got["subject"])
	}
	if f := got["from"].(map[string]any); f["email"] != "app@example.com" || f["name"] != "App" {
		t.Errorf("from = %v", f)
	}
	pers := got["personalizations"].([]any)[0].(map[string]any)
	if to := pers["to"].([]any)[0].(map[string]any); to["email"] != "zoe@example.com" || to["name"] != "Zoe" {
		t.Errorf("to = %v", to)
	}
	if len(pers["cc"].([]any)) != 1 || len(pers["bcc"].([]any)) != 1 {
		t.Errorf("cc/bcc = %v", pers)
	}
	c := got["content"].([]any)
	if c[0].(map[string]any)["type"] != "text/plain" || c[1].(map[string]any)["type"] != "text/html" {
		t.Errorf("content = %v", c)
	}
	a := got["attachments"].([]any)[0].(map[string]any)
	if a["content"] != base64.StdEncoding.EncodeToString([]byte("data")) || a["type"] != "application/octet-stream" || a["filename"] != "a.txt" {
		t.Errorf("attachment = %v", a)
	}
	if got["reply_to"].(map[string]any)["email"] != "r@example.com" {
		t.Errorf("reply_to = %v", got["reply_to"])
	}
}

func TestSendErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"errors":["bad"]}`, http.StatusBadRequest)
	}))
	defer srv.Close()
	m := mail.Message{From: "a@x.io", To: []string{"b@x.io"}, Subject: "s", Text: "t"}
	if err := New("key", WithHost(srv.URL)).Send(t.Context(), m); err == nil {
		t.Error("non-2xx accepted")
	}
	if err := New("").Send(t.Context(), m); err == nil {
		t.Error("empty key accepted")
	}
	if err := New("k").Send(t.Context(), mail.Message{To: []string{"b@x.io"}, Subject: "s", Text: "t"}); err == nil {
		t.Error("missing sender accepted")
	}
	hit := false
	never := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer never.Close()
	for name, bad := range map[string]mail.Message{
		"no To":      {From: "a@x.io", Cc: []string{"c@x.io"}, Subject: "s", Text: "t"},
		"no Subject": {From: "a@x.io", To: []string{"b@x.io"}, Text: "t"},
	} {
		if err := New("key", WithHost(never.URL)).Send(t.Context(), bad); err == nil || hit {
			t.Errorf("%s: err = %v, API called = %v", name, err, hit)
		}
	}
	m.Subject = "a\r\nBcc: x@x.io"
	if err := New("k").Send(t.Context(), m); err == nil {
		t.Error("injection accepted")
	}
}
