package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
)

func basic(password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("api:"+password))
}

func multipartBody(t *testing.T, fields map[string]string) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return w.FormDataContentType(), buf.Bytes()
}

func serve(h http.Handler, method, path, contentType, auth string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func okSubmit(called *payload.Batch, domain *string) SubmitFunc {
	return func(_ context.Context, d string, b payload.Batch) (int, any) {
		*domain = d
		*called = b
		return http.StatusOK, map[string]string{"id": "<x@y>"}
	}
}

func TestHealthNeedsNoCredentials(t *testing.T) {
	h := New(Options{APIKey: "secret", Health: map[string]bool{"ok": true}})
	rec := serve(h, http.MethodGet, "/health", "", "", nil)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestMessagesRequireTheKey(t *testing.T) {
	var b payload.Batch
	var d string
	h := New(Options{APIKey: "secret", Submit: okSubmit(&b, &d)})
	ct, body := multipartBody(t, map[string]string{"from": "a@b.test", "to": "c@d.test"})

	if rec := serve(h, http.MethodPost, "/v3/x/messages", ct, "", body); rec.Code != http.StatusUnauthorized {
		t.Errorf("no key: status = %d, want 401", rec.Code)
	}
	if rec := serve(h, http.MethodPost, "/v3/x/messages", ct, basic("nope"), body); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong key: status = %d, want 401", rec.Code)
	}
	if rec := serve(h, http.MethodPost, "/v3/x/messages", ct, basic("secret:extra"), body); rec.Code != http.StatusUnauthorized {
		t.Errorf("key with colon truncated: status = %d, want 401", rec.Code)
	}
	if rec := serve(h, http.MethodPost, "/v3/x/messages", ct, basic("secret"), body); rec.Code != http.StatusOK {
		t.Errorf("right key: status = %d, want 200", rec.Code)
	}
}

func TestMessagesPassDomainAndBatch(t *testing.T) {
	var b payload.Batch
	var d string
	h := New(Options{Submit: okSubmit(&b, &d)})
	ct, body := multipartBody(t, map[string]string{"from": "a@b.test", "to": "c@d.test", "subject": "s"})

	serve(h, http.MethodPost, "/v3/example.com/messages", ct, "", body)
	if d != "example.com" {
		t.Errorf("domain = %q", d)
	}
	if len(b.Recipients) != 1 || b.Recipients[0] != "c@d.test" || b.Subject != "s" {
		t.Errorf("batch = %+v", b)
	}
}

func TestNonMultipartIsRejected(t *testing.T) {
	var b payload.Batch
	var d string
	h := New(Options{Submit: okSubmit(&b, &d)})
	rec := serve(h, http.MethodPost, "/v3/x/messages", "application/json", "", []byte("{}"))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestOversizedBodyIsRefused(t *testing.T) {
	var b payload.Batch
	var d string
	h := New(Options{Submit: okSubmit(&b, &d)})
	ct, body := multipartBody(t, map[string]string{"html": strings.Repeat("a", MaxBodyBytes)})
	rec := serve(h, http.MethodPost, "/v3/x/messages", ct, "", body)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", rec.Code)
	}
	if rec.Header().Get("Connection") != "close" {
		t.Errorf("Connection header = %q, want close", rec.Header().Get("Connection"))
	}
}

func TestEventsAndNotFound(t *testing.T) {
	h := New(Options{})
	rec := serve(h, http.MethodGet, "/v3/x/events", "", "", nil)
	var page struct {
		Items []any `json:"items"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&page); err != nil || rec.Code != http.StatusOK || len(page.Items) != 0 {
		t.Errorf("events page = %d %v %+v", rec.Code, err, page)
	}
	if rec := serve(h, http.MethodGet, "/unknown", "", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown route status = %d, want 404", rec.Code)
	}
}
