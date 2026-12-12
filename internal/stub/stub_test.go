package stub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/mailpit"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
)

type fakeMailpit struct {
	mu      sync.Mutex
	sent    []mailpit.Message
	failFor []string
	srv     *httptest.Server
}

func newFakeMailpit(t *testing.T) *fakeMailpit {
	t.Helper()
	f := &fakeMailpit{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m mailpit.Message
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if slices.Contains(f.failFor, m.To[0].Email) {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		f.sent = append(f.sent, m)
		fmt.Fprintf(w, `{"ID":"m%d"}`, len(f.sent))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMailpit) stub() Stub {
	return Stub{Mailpit: &mailpit.Client{BaseURL: f.srv.URL, HTTP: f.srv.Client()}}
}

func TestSubmitDeliversEveryRecipient(t *testing.T) {
	f := newFakeMailpit(t)
	b := payload.Batch{
		From:       "Digest <hello@example.com>",
		Recipients: []string{"alice@example.com", "bob@example.com"},
		Subject:    "Hi %recipient.first_name%",
		HTML:       "<p>%recipient.first_name%</p>",
		Vars: map[string]map[string]string{
			"alice@example.com": {"first_name": "Alice"},
			"bob@example.com":   {"first_name": "Bob"},
		},
	}

	status, body := f.stub().Submit(t.Context(), "example.com", b)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %v", status, body)
	}
	if len(f.sent) != 2 {
		t.Fatalf("sent = %d, want 2", len(f.sent))
	}
	if f.sent[0].Subject != "Hi Alice" || f.sent[1].Subject != "Hi Bob" {
		t.Errorf("subjects = %q, %q", f.sent[0].Subject, f.sent[1].Subject)
	}
	if f.sent[0].From.Name != "Digest" || f.sent[0].From.Email != "hello@example.com" {
		t.Errorf("from = %+v", f.sent[0].From)
	}
}

func TestSubmitReportsPartialFailure(t *testing.T) {
	f := newFakeMailpit(t)
	f.failFor = []string{"first@example.com"}
	b := payload.Batch{
		From:       "hello@example.com",
		Recipients: []string{"first@example.com", "second@example.com"},
		Subject:    "s",
	}

	status, body := f.stub().Submit(t.Context(), "example.com", b)
	if status != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", status)
	}
	failed, _ := body.(map[string]any)["failed"].([]string)
	if !slices.Equal(failed, []string{"first@example.com"}) {
		t.Errorf("failed = %v", failed)
	}
	if len(f.sent) != 1 || f.sent[0].To[0].Email != "second@example.com" {
		t.Errorf("the recipient after the failure was not sent: %+v", f.sent)
	}
}

func TestSubmitRejectsEmptyBatch(t *testing.T) {
	f := newFakeMailpit(t)
	status, _ := f.stub().Submit(t.Context(), "example.com", payload.Batch{From: "a@b.test"})
	if status != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", status)
	}
}
