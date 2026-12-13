package payload

import (
	"bytes"
	"errors"
	"mime/multipart"
	"strings"
	"testing"
)

func buildMultipart(t *testing.T, fields [][2]string, files map[string][]byte) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range files {
		fw, err := w.CreateFormFile(name, "note.pdf")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return w.FormDataContentType(), buf.Bytes()
}

func TestParseCollectsRecipientsAndFields(t *testing.T) {
	ct, body := buildMultipart(t, [][2]string{
		{"from", "Digest <hello@example.com>"},
		{"to", "a@example.com"},
		{"to", "b@example.com"},
		{"subject", "Hi %recipient.first_name%"},
		{"html", "<p>x</p>"},
		{"h:List-Unsubscribe", "<%recipient.unsub%>"},
		{"v:email-id", "email-1"},
		{"recipient-variables", `{"a@example.com":{"first_name":"Alice","unsub":"u1"}}`},
	}, nil)

	b, err := Parse(ct, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(b.Recipients, ","); got != "a@example.com,b@example.com" {
		t.Errorf("recipients = %q", got)
	}
	if b.EmailID != "email-1" {
		t.Errorf("email id = %q", b.EmailID)
	}
	if b.From != "Digest <hello@example.com>" || b.Subject != "Hi %recipient.first_name%" {
		t.Errorf("fields = %+v", b)
	}
	if b.Headers["List-Unsubscribe"] != "<%recipient.unsub%>" {
		t.Errorf("headers = %v", b.Headers)
	}
	if b.Vars["a@example.com"]["first_name"] != "Alice" {
		t.Errorf("vars = %v", b.Vars)
	}
}

func TestParseKeepsAttachments(t *testing.T) {
	ct, body := buildMultipart(t, [][2]string{{"from", "a@b.test"}, {"to", "r@x.test"}},
		map[string][]byte{"attachment": []byte("%PDF-1.4 fake")})

	b, err := Parse(ct, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Attachments) != 1 {
		t.Fatalf("attachments = %d", len(b.Attachments))
	}
	a := b.Attachments[0]
	if a.Filename != "note.pdf" || string(a.Content) != "%PDF-1.4 fake" {
		t.Errorf("attachment = %+v", a)
	}
}

func TestParseRejectsNonMultipart(t *testing.T) {
	_, err := Parse("application/json", strings.NewReader("{}"))
	if !errors.Is(err, ErrNotMultipart) {
		t.Errorf("err = %v", err)
	}
}

func TestParseRejectsBadRecipientVariables(t *testing.T) {
	ct, body := buildMultipart(t, [][2]string{{"recipient-variables", "{not json"}}, nil)
	if _, err := Parse(ct, bytes.NewReader(body)); err == nil {
		t.Error("expected an error for invalid recipient-variables")
	}
}

func TestExpandOnlyReplacesOwnKeys(t *testing.T) {
	vars := map[string]string{"first_name": "Alice"}
	cases := map[string]string{
		"Hi %recipient.first_name%": "Hi Alice",
		"%recipient.unknown%":       "%recipient.unknown%",
		"%recipient.constructor%":   "%recipient.constructor%",
		"%RECIPIENT.first_name%":    "Alice",
		"no tokens here":            "no tokens here",
	}
	for in, want := range cases {
		if got := expand(in, vars); got != want {
			t.Errorf("expand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHeaderValueCleansUnexpandedTokens(t *testing.T) {
	vars := map[string]string{"list_unsubscribe": "https://example.com/u?x=1"}
	got := headerValue("<%recipient.list_unsubscribe%>, <%tag_unsubscribe_email%>", vars)
	if got != "<https://example.com/u?x=1>" {
		t.Errorf("headerValue = %q", got)
	}
}

func TestMessageSplitsReplyToAndMessageID(t *testing.T) {
	b := Batch{
		From:    "a@b.test",
		Subject: "s",
		Headers: map[string]string{
			"Reply-To":   "reply@example.com",
			"Message-ID": "<abc@example.com>",
			"X-Custom":   "v",
		},
		Vars: map[string]map[string]string{},
	}
	m := b.Message("r@x.test")
	if m.ReplyTo != "reply@example.com" || m.MessageID != "abc@example.com" {
		t.Errorf("reply-to/message-id = %q / %q", m.ReplyTo, m.MessageID)
	}
	if m.Headers["X-Custom"] != "v" || len(m.Headers) != 1 {
		t.Errorf("headers = %v", m.Headers)
	}
}
