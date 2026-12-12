package spool

import (
	"errors"
	"testing"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
)

func openTemp(t *testing.T, dir string) *Spool {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPutLoadRemove(t *testing.T) {
	s := openTemp(t, t.TempDir())
	if err := s.Put("one", Record{Domain: "example.test", Batch: payload.Batch{Subject: "s"}}); err != nil {
		t.Fatal(err)
	}

	rec, err := s.Load("one")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Domain != "example.test" || rec.Batch.Subject != "s" {
		t.Errorf("loaded = %+v", rec)
	}

	if err := s.Remove("one"); err != nil {
		t.Fatal(err)
	}
	ids, err := s.Pending()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Errorf("pending after remove = %v", ids)
	}
}

func TestProgressSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put("b1", Record{Domain: "example.test", Batch: payload.Batch{Subject: "s"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkHandled("b1", "a@x.test"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openTemp(t, dir)
	ids, err := reopened.Pending()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "b1" {
		t.Errorf("pending after reopen = %v", ids)
	}
	handled, err := reopened.Handled("b1")
	if err != nil {
		t.Fatal(err)
	}
	if !handled["a@x.test"] || len(handled) != 1 {
		t.Errorf("handled after reopen = %v", handled)
	}
}

func TestMarkHandledIsIdempotent(t *testing.T) {
	s := openTemp(t, t.TempDir())
	if err := s.Put("b1", Record{Domain: "example.test"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.MarkHandled("b1", "a@x.test"); err != nil {
			t.Fatal(err)
		}
	}
	handled, err := s.Handled("b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(handled) != 1 {
		t.Errorf("handled = %v, want one entry", handled)
	}
}

func TestRemoveClearsProgress(t *testing.T) {
	s := openTemp(t, t.TempDir())
	if err := s.Put("b1", Record{Domain: "example.test"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkHandled("b1", "a@x.test"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("b1"); err != nil {
		t.Fatal(err)
	}

	var rows int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM handled`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("progress rows after remove = %d, want 0", rows)
	}
}

func TestCorruptPayloadIsQuarantined(t *testing.T) {
	s := openTemp(t, t.TempDir())
	if err := s.Put("bad", Record{Domain: "example.test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE batches SET payload = ? WHERE id = ?`, []byte("{garbage"), "bad"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Load("bad"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load error = %v, want ErrCorrupt", err)
	}
	if err := s.Quarantine("bad"); err != nil {
		t.Fatal(err)
	}

	ids, err := s.Pending()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Errorf("pending = %v, want none after quarantine", ids)
	}
	if _, err := s.Load("bad"); err == nil {
		t.Error("quarantined batch still loads")
	}
}
