package spool

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenAddsColumnsToAnOlderDatabase(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		kind TEXT NOT NULL,
		message_id TEXT NOT NULL,
		recipient TEXT NOT NULL,
		occurred_at INTEGER NOT NULL,
		UNIQUE (kind, message_id, recipient))`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	if err := s.RecordEvent("Delivery", "m", "p", "permanent", "a@x.test", time.Now()); err != nil {
		t.Fatalf("event write against an upgraded database: %v", err)
	}
}

func TestSuppressionIsCaseInsensitive(t *testing.T) {
	s := openTemp(t, t.TempDir())
	if err := s.Suppress("Gone@Example.test", "bounce"); err != nil {
		t.Fatal(err)
	}
	blocked, err := s.IsSuppressed("  gone@example.TEST ")
	if err != nil {
		t.Fatal(err)
	}
	if !blocked {
		t.Error("suppression not matched case-insensitively")
	}
	other, err := s.IsSuppressed("kept@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if other {
		t.Error("unrelated address reported as suppressed")
	}
}

func TestBatchedSuppressionLookup(t *testing.T) {
	s := openTemp(t, t.TempDir())
	for _, addr := range []string{"Gone@Example.test", "b@example.test"} {
		if err := s.Suppress(addr, "bounce"); err != nil {
			t.Fatal(err)
		}
	}
	blocked, err := s.Suppressed([]string{
		"  GONE@example.TEST ", "keep@example.test", "b@example.test", "Gone@Example.test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !blocked["gone@example.test"] || !blocked["b@example.test"] || len(blocked) != 2 {
		t.Errorf("blocked = %v", blocked)
	}
}

func TestMarkDeliveredRecordsOutcomeInOneGo(t *testing.T) {
	s := openTemp(t, t.TempDir())
	if err := s.Put("b1", Record{Domain: "example.test"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDelivered("b1", "a@x.test", "<m@example.test>", "email-1"); err != nil {
		t.Fatal(err)
	}
	handled, err := s.Handled("b1")
	if err != nil {
		t.Fatal(err)
	}
	if !handled["a@x.test"] {
		t.Errorf("handled = %v", handled)
	}
	if err := s.RecordEvent("Delivery", "ses-1", "m@example.test", "", "a@x.test", time.Now()); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Events(EventQuery{Ascending: true, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].EmailID != "email-1" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestEventsAreRecorded(t *testing.T) {
	s := openTemp(t, t.TempDir())
	if err := s.RecordEvent("Bounce", "ses-1", "", "", "a@x.test", time.Now()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE message_id = 'ses-1'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("recorded events = %d, want 1", n)
	}
}

func TestRecordEventIsIdempotent(t *testing.T) {
	s := openTemp(t, t.TempDir())
	at := time.Now()
	for range 2 {
		if err := s.RecordEvent("Bounce", "ses-1", "", "", "a@x.test", at); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("rows = %d, want 1 after a redelivery", n)
	}
}

func TestEventsJoinTheSentMapping(t *testing.T) {
	s := openTemp(t, t.TempDir())
	at := time.Now()
	if err := s.RememberMessage("<mapped@example.test>", "email-1"); err != nil {
		t.Fatal(err)
	}
	for _, mid := range []string{"<mapped@example.test>", "<unmapped@example.test>"} {
		if err := s.RecordEvent("Delivery", "ses-"+mid, mid, "", "a@x.test", at); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.Events(EventQuery{Ascending: true, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want the mapped event only", rows)
	}
	if rows[0].EmailID != "email-1" || rows[0].ProviderID != "mapped@example.test" {
		t.Errorf("row = %+v", rows[0])
	}
}

func TestEventsAreFilteredAndPaged(t *testing.T) {
	s := openTemp(t, t.TempDir())
	if err := s.RememberMessage("m@example.test", "email-1"); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	for i, kind := range []string{"Delivery", "Bounce", "Complaint"} {
		if err := s.RecordEvent(kind, "ses-"+kind, "m@example.test", "", "a@x.test",
			at.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}

	bounces, err := s.Events(EventQuery{Kinds: []string{"Bounce"}, Ascending: true, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(bounces) != 1 || bounces[0].Kind != "Bounce" {
		t.Fatalf("kinds filter returned %+v", bounces)
	}

	first, err := s.Events(EventQuery{Ascending: true, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 {
		t.Fatalf("first page = %d rows, want 2", len(first))
	}
	last := first[len(first)-1]
	second, err := s.Events(EventQuery{Ascending: true, Limit: 2,
		AfterTS: last.OccurredAt, AfterID: last.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || second[0].ID == last.ID {
		t.Errorf("second page = %+v", second)
	}
}
