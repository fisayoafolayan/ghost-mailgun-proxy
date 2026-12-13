package ses

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/sigv4"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/spool"
)

const (
	dropConnection = -1
	garbageSuccess = -2
)

type sesRequest struct {
	Path        string
	Authorized  bool
	FromAddress string
	ToAddress   string
	RawMessage  string
}

type fakeSES struct {
	mu       sync.Mutex
	requests []sesRequest
	statuses []int
	gate     chan struct{}
	srv      *httptest.Server
}

func newFakeSES(t *testing.T, statuses ...int) *fakeSES {
	return newGatedFakeSES(t, nil, statuses...)
}

func newGatedFakeSES(t *testing.T, gate chan struct{}, statuses ...int) *fakeSES {
	t.Helper()
	f := &fakeSES{statuses: statuses, gate: gate}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			FromEmailAddress string `json:"FromEmailAddress"`
			Destination      struct {
				ToAddresses []string `json:"ToAddresses"`
			} `json:"Destination"`
			Content struct {
				Raw struct {
					Data string `json:"Data"`
				} `json:"Raw"`
			} `json:"Content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		raw, _ := base64.StdEncoding.DecodeString(body.Content.Raw.Data)

		f.mu.Lock()
		f.requests = append(f.requests, sesRequest{
			Path:        r.URL.Path,
			Authorized:  strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/"),
			FromAddress: body.FromEmailAddress,
			ToAddress:   body.Destination.ToAddresses[0],
			RawMessage:  string(raw),
		})
		status := http.StatusOK
		if len(f.statuses) > 0 {
			status = f.statuses[0]
			f.statuses = f.statuses[1:]
		}
		f.mu.Unlock()

		if f.gate != nil {
			<-f.gate
		}
		switch status {
		case dropConnection:
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				conn.Close()
			}
		case garbageSuccess:
			_, _ = w.Write([]byte("not json"))
		case http.StatusOK:
			_, _ = w.Write([]byte(`{"MessageId":"ses-1"}`))
		default:
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"simulated"}`))
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSES) recorded() []sesRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sesRequest(nil), f.requests...)
}

func (f *fakeSES) waitForRequests(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(f.recorded()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d SES request(s), got %d", n, len(f.recorded()))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func newRelayIn(t *testing.T, srv *fakeSES, dir string, opts Options) *Relay {
	t.Helper()
	sp, err := spool.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	opts.Spool = sp
	client := NewClient(Config{
		Region:      "us-east-1",
		Endpoint:    srv.srv.URL,
		Credentials: sigv4.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"},
	})
	r, err := NewRelay(client, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestBuildGeneratesMessageIDOnTheFromDomain(t *testing.T) {
	raw, err := build(payload.Message{
		From:    "Digest <hello@example.com>",
		To:      "reader@example.com",
		Subject: "Subject",
		Text:    "Hello",
	})
	if err != nil {
		t.Fatal(err)
	}

	var value string
	for line := range strings.SplitSeq(string(raw), "\r\n") {
		if v, ok := strings.CutPrefix(line, "Message-ID: "); ok {
			value = v
		}
	}
	if value == "" {
		t.Fatal("no Message-ID header")
	}
	local, domain, ok := strings.Cut(strings.Trim(value, "<>"), "@")
	if !ok || domain != "example.com" || len(local) != 32 {
		t.Errorf("Message-ID = %q", value)
	}
}

func newRelay(t *testing.T, srv *fakeSES, mailFrom string, concurrency int, rate float64) *Relay {
	t.Helper()
	return newRelayIn(t, srv, t.TempDir(), Options{
		MailFrom:     mailFrom,
		Concurrency:  concurrency,
		SendRate:     rate,
		BatchWorkers: 2,
	})
}

func drained(t *testing.T, r *Relay) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if !r.Drain(ctx) {
		t.Fatal("relay did not drain in time")
	}
}

func pendingCount(t *testing.T, dir string) int {
	t.Helper()
	sp, err := spool.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := sp.Pending()
	if err != nil {
		t.Fatal(err)
	}
	return len(ids)
}

func TestBuildMessageIsMultipartWithHeaders(t *testing.T) {
	raw, err := build(payload.Message{
		From:      "Digest <hello@example.com>",
		To:        "reader@example.com",
		Subject:   "Lost in Translation",
		Text:      "Hello",
		HTML:      "<p>Hello</p>",
		MessageID: "abc@example.com",
		Headers:   map[string]string{"List-Unsubscribe": "<https://example.com/u?x=1>"},
	})
	if err != nil {
		t.Fatal(err)
	}
	mime := string(raw)
	for _, want := range []string{
		"To: reader@example.com",
		"Subject: Lost in Translation",
		"multipart/alternative",
		"List-Unsubscribe: <https://example.com/u?x=1>",
		"Message-ID: <abc@example.com>",
	} {
		if !strings.Contains(mime, want) {
			t.Errorf("message is missing %q", want)
		}
	}
	if strings.Contains(strings.ReplaceAll(mime, "\r\n", ""), "\n") {
		t.Error("message has bare LF line endings")
	}
	if n := strings.Count(mime, "\r\nTo:"); n != 1 {
		t.Errorf("To header appears %d times, want 1", n)
	}
	for _, header := range []string{"User-Agent:", "X-Mailer:"} {
		if strings.Contains(mime, header) {
			t.Errorf("message carries %q", header)
		}
	}
}

func TestSubmitSendsEachRecipientExpanded(t *testing.T) {
	srv := newFakeSES(t)
	r := newRelay(t, srv, "", 2, 0)

	status, _ := r.Submit(t.Context(), "example.com", payload.Batch{
		From:       "hello@example.com",
		Recipients: []string{"alice@example.com", "bob@example.com"},
		Subject:    "Hi %recipient.first_name%",
		HTML:       "<p>Hi %recipient.first_name%</p>",
		Vars: map[string]map[string]string{
			"alice@example.com": {"first_name": "Alice"},
			"bob@example.com":   {"first_name": "Bob"},
		},
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	drained(t, r)

	got := srv.recorded()
	if len(got) != 2 {
		t.Fatalf("SES calls = %d, want 2", len(got))
	}
	bySubject := map[string]string{}
	for _, req := range got {
		if !req.Authorized || req.Path != "/v2/email/outbound-emails" {
			t.Errorf("request = %+v", req)
		}
		if strings.Contains(req.RawMessage, "Subject: Hi Alice") {
			bySubject["alice"] = req.ToAddress
		}
		if strings.Contains(req.RawMessage, "Subject: Hi Bob") {
			bySubject["bob"] = req.ToAddress
		}
	}
	if bySubject["alice"] != "alice@example.com" || bySubject["bob"] != "bob@example.com" {
		t.Errorf("per-recipient subjects wrong: %v", bySubject)
	}
}

func TestCompletedBatchIsRemovedFromDisk(t *testing.T) {
	srv := newFakeSES(t)
	dir := t.TempDir()
	r := newRelayIn(t, srv, dir, Options{MailFrom: "hello@example.com", Concurrency: 1, BatchWorkers: 1})
	r.Submit(t.Context(), "example.com", payload.Batch{
		Recipients: []string{"a@b.test"}, Subject: "s",
	})
	drained(t, r)

	if n := pendingCount(t, dir); n != 0 {
		t.Errorf("pending batches on disk = %d, want 0", n)
	}
}

func TestRetriesRetryableErrors(t *testing.T) {
	srv := newFakeSES(t, http.StatusInternalServerError, http.StatusOK)
	r := newRelay(t, srv, "", 1, 0)
	r.Submit(t.Context(), "example.com", payload.Batch{
		From: "hello@example.com", Recipients: []string{"retry@example.com"}, Subject: "s",
	})
	drained(t, r)

	if n := len(srv.recorded()); n != 2 {
		t.Errorf("SES calls = %d, want 2 (one retry)", n)
	}
}

func TestDroppedConnectionIsRetried(t *testing.T) {
	srv := newFakeSES(t, dropConnection, http.StatusOK)
	r := newRelay(t, srv, "", 1, 0)
	r.Submit(t.Context(), "example.com", payload.Batch{
		From: "hello@example.com", Recipients: []string{"drop@example.com"}, Subject: "s",
	})
	drained(t, r)

	if n := len(srv.recorded()); n != 2 {
		t.Errorf("SES calls = %d, want 2 (a dropped connection is retried)", n)
	}
}

func TestAcceptedSendWithUnreadableBodyIsNotRetried(t *testing.T) {
	srv := newFakeSES(t, garbageSuccess)
	r := newRelay(t, srv, "", 1, 0)
	r.Submit(t.Context(), "example.com", payload.Batch{
		From: "hello@example.com", Recipients: []string{"ok@example.com"}, Subject: "s",
	})
	drained(t, r)

	if n := len(srv.recorded()); n != 1 {
		t.Errorf("SES calls = %d, want 1 (a 200 is a sent message even if its body is unreadable)", n)
	}
}

func TestNonRetryableErrorIsNotRetried(t *testing.T) {
	srv := newFakeSES(t, http.StatusBadRequest)
	r := newRelay(t, srv, "", 1, 0)
	r.Submit(t.Context(), "example.com", payload.Batch{
		From: "hello@example.com", Recipients: []string{"bad@example.com"}, Subject: "s",
	})
	drained(t, r)

	if n := len(srv.recorded()); n != 1 {
		t.Errorf("SES calls = %d, want 1", n)
	}
}

func TestSubmitRejectsMissingSenderAndRecipients(t *testing.T) {
	srv := newFakeSES(t)
	r := newRelay(t, srv, "", 1, 0)

	if status, _ := r.Submit(t.Context(), "example.com", payload.Batch{Recipients: []string{"a@b.test"}}); status != http.StatusBadRequest {
		t.Errorf("no sender: status = %d, want 400", status)
	}
	if status, _ := r.Submit(t.Context(), "example.com", payload.Batch{From: "a@b.test"}); status != http.StatusBadRequest {
		t.Errorf("no recipients: status = %d, want 400", status)
	}
}

func TestMailFromFallsBackWhenRequestHasNone(t *testing.T) {
	srv := newFakeSES(t)
	r := newRelay(t, srv, "newsletter@example.com", 1, 0)
	r.Submit(t.Context(), "example.com", payload.Batch{
		Recipients: []string{"a@b.test"}, Subject: "s",
	})
	drained(t, r)

	if got := srv.recorded(); len(got) != 1 || got[0].FromAddress != "newsletter@example.com" {
		t.Errorf("requests = %+v", got)
	}
}

func TestPacerSpacesSends(t *testing.T) {
	srv := newFakeSES(t)
	r := newRelay(t, srv, "", 1, 20)
	start := time.Now()
	r.Submit(t.Context(), "example.com", payload.Batch{
		From: "hello@example.com", Recipients: []string{"a@b.test", "c@d.test", "e@f.test"}, Subject: "s",
	})
	drained(t, r)

	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Errorf("three sends at 20/s finished in %v, want at least 100ms", elapsed)
	}
}

func TestStoreFailureReturns503(t *testing.T) {
	srv := newFakeSES(t)
	dir := t.TempDir()
	r := newRelayIn(t, srv, dir, Options{MailFrom: "hello@example.com", Concurrency: 1, BatchWorkers: 1})

	if err := r.opts.Spool.Close(); err != nil {
		t.Fatal(err)
	}
	status, _ := r.Submit(t.Context(), "example.com", payload.Batch{
		Recipients: []string{"a@b.test"}, Subject: "s",
	})
	if status != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 when the batch cannot be stored", status)
	}
	drained(t, r)
}

func TestSubmitAfterDrainReturns503(t *testing.T) {
	srv := newFakeSES(t)
	r := newRelay(t, srv, "hello@example.com", 1, 0)
	drained(t, r)

	status, _ := r.Submit(t.Context(), "example.com", payload.Batch{
		Recipients: []string{"a@b.test"}, Subject: "s",
	})
	if status != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 after drain", status)
	}
}

func TestAbandonedBatchStaysOnDiskAndResumes(t *testing.T) {
	gate := make(chan struct{})
	srv := newGatedFakeSES(t, gate)
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)

	dir := t.TempDir()
	opts := Options{MailFrom: "hello@example.com", Concurrency: 1, BatchWorkers: 1}
	r := newRelayIn(t, srv, dir, opts)
	r.Submit(t.Context(), "example.com", payload.Batch{
		Recipients: []string{"first@example.com", "second@example.com"}, Subject: "s",
	})
	srv.waitForRequests(t, 1)

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if r.Drain(ctx) {
		t.Fatal("Drain reported success while a send was still blocked")
	}
	if n := pendingCount(t, dir); n != 1 {
		t.Fatalf("pending batches after abandon = %d, want 1", n)
	}

	release()
	before := len(srv.recorded())
	resumed := newRelayIn(t, srv, dir, opts)
	drained(t, resumed)

	after := srv.recorded()[before:]
	seen := map[string]bool{}
	for _, req := range after {
		seen[req.ToAddress] = true
	}
	if !seen["first@example.com"] || !seen["second@example.com"] {
		t.Errorf("after resume, sent to %v; want both recipients", seen)
	}
	if n := pendingCount(t, dir); n != 0 {
		t.Errorf("pending batches after resume = %d, want 0", n)
	}
}

func TestResumeSkipsRecipientsAlreadyHandled(t *testing.T) {
	srv := newFakeSES(t)
	dir := t.TempDir()
	sp, err := spool.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	batch := payload.Batch{
		From:       "hello@example.com",
		Recipients: []string{"done@example.com", "todo@example.com"},
		Subject:    "s",
	}
	if err := sp.Put("fixed-batch", spool.Record{Domain: "example.com", Batch: batch}); err != nil {
		t.Fatal(err)
	}
	if err := sp.MarkHandled("fixed-batch", "done@example.com"); err != nil {
		t.Fatal(err)
	}

	r := newRelayIn(t, srv, dir, Options{Concurrency: 1, BatchWorkers: 1})
	drained(t, r)

	got := srv.recorded()
	if len(got) != 1 || got[0].ToAddress != "todo@example.com" {
		t.Errorf("requests = %+v, want only todo@example.com", got)
	}
}

func TestSesMessageIDIsMappedForAnalytics(t *testing.T) {
	f := newFakeSES(t)
	dir := t.TempDir()
	r := newRelayIn(t, f, dir, Options{
		MailFrom:     "news@example.com",
		Concurrency:  2,
		SendRate:     1000,
		BatchWorkers: 1,
	})

	b := payload.Batch{
		From:       "news@example.com",
		Recipients: []string{"reader@example.com"},
		Subject:    "Hi",
		Text:       "Hello",
		EmailID:    "email-1",
	}
	if status, _ := r.Submit(t.Context(), "example.com", b); status != http.StatusOK {
		t.Fatalf("submit status = %d", status)
	}
	drained(t, r)

	sp, err := spool.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := sp.RecordEvent("Delivery", "ses-1", "ses-1", "", "reader@example.com", time.Now()); err != nil {
		t.Fatal(err)
	}
	rows, err := sp.Events(spool.EventQuery{Ascending: true, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].EmailID != "email-1" {
		t.Errorf("events = %+v, want the event matched to email-1", rows)
	}
}
