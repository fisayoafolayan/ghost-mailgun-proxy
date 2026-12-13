package sesevents

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/sqs"
)

type fakeQueue struct {
	batches [][]sqs.Message
	deleted []string
}

func (q *fakeQueue) Receive(context.Context, int, int) ([]sqs.Message, error) {
	if len(q.batches) == 0 {
		return nil, nil
	}
	b := q.batches[0]
	q.batches = q.batches[1:]
	return b, nil
}

func (q *fakeQueue) Delete(_ context.Context, receipt string) error {
	q.deleted = append(q.deleted, receipt)
	return nil
}

type fakeStore struct {
	events     []string
	suppressed map[string]string
	err        error
}

func (f *fakeStore) RecordEvent(kind, _, providerID, severity, recipient string, _ time.Time) error {
	if f.err != nil {
		return f.err
	}
	f.events = append(f.events, kind+" "+providerID+" "+severity+" "+recipient)
	return nil
}

func (f *fakeStore) Suppress(address, reason string) error {
	if f.err != nil {
		return f.err
	}
	if f.suppressed == nil {
		f.suppressed = map[string]string{}
	}
	f.suppressed[address] = reason
	return nil
}

func snsBody(t *testing.T, message string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"Type": "Notification", "MessageId": "sns-1", "Message": message})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	permanentBounce = `{"eventType":"Bounce","mail":{"messageId":"ses-1"},"bounce":{"bounceType":"Permanent","bouncedRecipients":[{"emailAddress":"gone@x.test"}]}}`
	transientBounce = `{"eventType":"Bounce","mail":{"messageId":"ses-2"},"bounce":{"bounceType":"Transient","bouncedRecipients":[{"emailAddress":"slow@x.test"}]}}`
	complaint       = `{"eventType":"Complaint","mail":{"messageId":"ses-3"},"complaint":{"complainedRecipients":[{"emailAddress":"c@x.test"}]}}`
	open            = `{"eventType":"Open","mail":{"messageId":"ses-6","destination":["o@x.test"],"commonHeaders":{"messageId":"<email-1.abcdef@example.com>"}},"open":{"timestamp":"2026-12-13T10:00:00.000Z","ipAddress":"192.0.2.1","userAgent":"Mozilla/5.0"}}`
)

func TestPollerStoresSuppressesAndDeletes(t *testing.T) {
	t.Parallel()
	q := &fakeQueue{batches: [][]sqs.Message{{
		{ID: "a", ReceiptHandle: "r1", Body: snsBody(t, permanentBounce)},
		{ID: "b", ReceiptHandle: "r2", Body: "not json"},
		{ID: "c", ReceiptHandle: "r3", Body: complaint},
		{ID: "d", ReceiptHandle: "r4", Body: snsBody(t, transientBounce)},
		{ID: "e", ReceiptHandle: "r5", Body: snsBody(t, open)},
	}}}
	store := &fakeStore{}
	p := &Poller{Queue: q, Store: store}
	if err := p.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := len(q.deleted); got != 5 {
		t.Errorf("deleted %d messages, want 5 (unreadable ones are discarded, not retried)", got)
	}
	if len(store.events) != 4 {
		t.Errorf("events = %v", store.events)
	}
	if store.suppressed["gone@x.test"] != "bounce" || store.suppressed["c@x.test"] != "complaint" {
		t.Errorf("suppressed = %v", store.suppressed)
	}
	if _, ok := store.suppressed["slow@x.test"]; ok {
		t.Error("transient bounce suppressed the address")
	}
}

func TestRawDeliveryIsAccepted(t *testing.T) {
	t.Parallel()
	q := &fakeQueue{batches: [][]sqs.Message{{{ID: "a", ReceiptHandle: "r1", Body: complaint}}}}
	store := &fakeStore{}
	if err := (&Poller{Queue: q, Store: store}).Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.suppressed["c@x.test"] != "complaint" {
		t.Errorf("suppressed = %v", store.suppressed)
	}
}

func TestMessageStaysQueuedWhenStoreFails(t *testing.T) {
	t.Parallel()
	q := &fakeQueue{batches: [][]sqs.Message{{{ID: "a", ReceiptHandle: "r1", Body: snsBody(t, permanentBounce)}}}}
	store := &fakeStore{err: errors.New("disk full")}
	if err := (&Poller{Queue: q, Store: store}).Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(q.deleted) != 0 {
		t.Errorf("deleted %v; a message the store could not record must stay queued", q.deleted)
	}
}

func TestParseCarriesProviderIDAndSeverity(t *testing.T) {
	t.Parallel()
	events, err := Parse(`{"eventType":"Bounce","mail":{"messageId":"ses-1","commonHeaders":{"messageId":"<email-1.abcdef@example.com>"}},"bounce":{"bounceType":"Permanent","bouncedRecipients":[{"emailAddress":"gone@x.test"}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].ProviderID != "<email-1.abcdef@example.com>" || events[0].Severity != "permanent" {
		t.Errorf("event = %+v", events[0])
	}

	delivery, err := Parse(`{"eventType":"Delivery","mail":{"messageId":"ses-2"},"delivery":{"recipients":["d@x.test"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	if delivery[0].ProviderID != "ses-2" {
		t.Errorf("provider id falls back to the SES id, got %+v", delivery[0])
	}
}

func TestParseEvents(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		message  string
		kind     string
		count    int
		suppress bool
	}{
		{"permanent bounce", permanentBounce, "Bounce", 1, true},
		{"transient bounce", transientBounce, "Bounce", 1, false},
		{"complaint", complaint, "Complaint", 1, true},
		{"open", open, "Open", 1, false},
		{"delivery", `{"eventType":"Delivery","mail":{"messageId":"ses-4"},"delivery":{"recipients":["d@x.test"]}}`, "Delivery", 1, false},
		{"send is ignored", `{"eventType":"Send","mail":{"messageId":"ses-5"}}`, "", 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			events, err := Parse(c.message)
			if err != nil {
				t.Fatal(err)
			}
			if len(events) != c.count {
				t.Fatalf("got %d events, want %d", len(events), c.count)
			}
			if c.count == 1 && (events[0].Kind != c.kind || events[0].Suppress != c.suppress) {
				t.Errorf("got %+v", events[0])
			}
		})
	}
}
