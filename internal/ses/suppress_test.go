package ses

import (
	"net/http"
	"testing"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
)

func TestSuppressedRecipientIsNotSent(t *testing.T) {
	srv := newFakeSES(t)
	r := newRelayIn(t, srv, t.TempDir(), Options{MailFrom: "hello@example.com", Concurrency: 1, BatchWorkers: 1})
	if err := r.opts.Spool.Suppress("Blocked@Example.test", "bounce"); err != nil {
		t.Fatal(err)
	}
	status, _ := r.Submit(t.Context(), "example.com", payload.Batch{
		Recipients: []string{"blocked@example.test", "ok@example.test"},
		Subject:    "s",
	})
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	drained(t, r)
	got := srv.recorded()
	if len(got) != 1 || got[0].ToAddress != "ok@example.test" {
		t.Errorf("SES calls = %+v, want only ok@example.test", got)
	}
}
