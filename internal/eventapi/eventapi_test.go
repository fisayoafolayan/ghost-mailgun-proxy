package eventapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/spool"
)

type page struct {
	Items []struct {
		Event     string  `json:"event"`
		ID        string  `json:"id"`
		Timestamp float64 `json:"timestamp"`
		Recipient string  `json:"recipient"`
		Severity  string  `json:"severity"`
		Message   struct {
			Headers map[string]string `json:"headers"`
		} `json:"message"`
		UserVariables map[string]string `json:"user-variables"`
	} `json:"items"`
	Paging map[string]string `json:"paging"`
}

func seeded(t *testing.T) *spool.Spool {
	t.Helper()
	s, err := spool.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	if err := s.RememberMessage("provider-1", "email-1"); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Minute)
	seed := []struct{ kind, severity string }{
		{"Delivery", ""},
		{"Bounce", "permanent"},
		{"Complaint", ""},
		{"Open", ""},
	}
	for i, e := range seed {
		if err := s.RecordEvent(e.kind, "ses-"+e.kind, "provider-1", e.severity, "reader@example.com",
			at.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func get(t *testing.T, h http.HandlerFunc, target, rest string) (*httptest.ResponseRecorder, page) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.SetPathValue("domain", "example.com")
	req.SetPathValue("rest", rest)
	rec := httptest.NewRecorder()
	h(rec, req)

	var p page
	if rec.Code == http.StatusOK {
		if err := json.NewDecoder(rec.Body).Decode(&p); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return rec, p
}

func TestServesStoredEventsInMailgunShape(t *testing.T) {
	h := Handler(seeded(t))
	rec, p := get(t, h, "/v3/example.com/events?limit=300&ascending=yes&event=delivered+OR+opened+OR+failed+OR+unsubscribed+OR+complained", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(p.Items) != 4 {
		t.Fatalf("items = %+v", p.Items)
	}
	if p.Items[0].Event != "delivered" || p.Items[1].Event != "failed" ||
		p.Items[2].Event != "complained" || p.Items[3].Event != "opened" {
		t.Errorf("event names = %q, %q, %q, %q",
			p.Items[0].Event, p.Items[1].Event, p.Items[2].Event, p.Items[3].Event)
	}
	if p.Items[1].Severity != "permanent" {
		t.Errorf("severity = %q", p.Items[1].Severity)
	}
	if p.Items[0].Message.Headers["message-id"] != "provider-1" || p.Items[0].Recipient != "reader@example.com" {
		t.Errorf("item = %+v", p.Items[0])
	}
	if p.Items[0].UserVariables["email-id"] != "email-1" {
		t.Errorf("user variables = %v", p.Items[0].UserVariables)
	}
	if p.Items[0].Timestamp <= 0 {
		t.Errorf("timestamp = %v", p.Items[0].Timestamp)
	}
	next, err := url.Parse(p.Paging["next"])
	if err != nil || !strings.HasPrefix(next.Path, "/v3/example.com/events/") {
		t.Errorf("paging next = %q (%v)", p.Paging["next"], err)
	}
}

func TestFiltersByEventName(t *testing.T) {
	h := Handler(seeded(t))
	rec, p := get(t, h, "/v3/example.com/events?event=failed", "")
	if rec.Code != http.StatusOK || len(p.Items) != 1 || p.Items[0].Event != "failed" {
		t.Errorf("status = %d, items = %+v", rec.Code, p.Items)
	}

	_, opened := get(t, h, "/v3/example.com/events?event=opened", "")
	if len(opened.Items) != 1 || opened.Items[0].Event != "opened" {
		t.Errorf("opened filter = %+v", opened.Items)
	}

	_, none := get(t, h, "/v3/example.com/events?event=unsubscribed", "")
	if len(none.Items) != 0 || len(none.Paging) != 0 {
		t.Errorf("unmatched filter returned %+v", none)
	}
}

func TestPagingServesTheRemainder(t *testing.T) {
	h := Handler(seeded(t))
	_, first := get(t, h, "/v3/example.com/events?limit=2&ascending=yes", "")
	if len(first.Items) != 2 || first.Paging["next"] == "" {
		t.Fatalf("first page = %+v", first)
	}

	u, err := url.Parse(first.Paging["next"])
	if err != nil {
		t.Fatal(err)
	}
	_, second := get(t, h, u.Path+"?limit=2&ascending=yes", lastSegment(u.Path))
	if len(second.Items) != 2 || second.Items[0].Event != "complained" || second.Items[1].Event != "opened" {
		t.Errorf("second page = %+v", second.Items)
	}
}

func TestBadTokenIsRejected(t *testing.T) {
	h := Handler(seeded(t))
	rec, _ := get(t, h, "/v3/example.com/events", "not-a-token")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func lastSegment(s string) string {
	parts := strings.Split(s, "/")
	return parts[len(parts)-1]
}
