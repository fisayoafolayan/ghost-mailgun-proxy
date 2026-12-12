package ses

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestLogsOmitRecipientAddressesAndSubjects(t *testing.T) {
	var out lockedBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	srv := newFakeSES(t, http.StatusBadRequest)
	r := newRelay(t, srv, "hello@example.com", 1, 0)
	r.Submit(t.Context(), "example.com", payload.Batch{
		From:       "hello@example.com",
		Recipients: []string{"private@example.test"},
		Subject:    "Private subject",
	})
	drained(t, r)

	logs := out.String()
	if !strings.Contains(logs, "send failed") {
		t.Fatalf("expected a failed send to be logged, got:\n%s", logs)
	}
	for _, leak := range []string{"private@example.test", "Private subject"} {
		if strings.Contains(logs, leak) {
			t.Errorf("logs contain %q:\n%s", leak, logs)
		}
	}
}
