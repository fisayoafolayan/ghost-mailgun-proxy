package ses

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/sigv4"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/spool"
)

const crashHelperEnv = "GMP_CRASH_HELPER"

func TestCrashHelper(t *testing.T) {
	if os.Getenv(crashHelperEnv) == "" {
		t.Skip("runs only as a child process of TestKilledMidBatchResumesWithoutResendingHandled")
	}
	sp, err := spool.Open(os.Getenv("GMP_SPOOL_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewRelay(testClient(os.Getenv("GMP_SES_URL")), Options{
		Concurrency:  1,
		BatchWorkers: 1,
		Spool:        sp,
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Hour)
}

func testClient(endpoint string) *Client {
	return NewClient(Config{
		Region:      "us-east-1",
		Endpoint:    endpoint,
		Credentials: sigv4.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"},
	})
}

type slowSES struct {
	mu   sync.Mutex
	sent []string
	srv  *httptest.Server
}

func newSlowSES(t *testing.T, delay time.Duration) *slowSES {
	t.Helper()
	s := &slowSES{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Destination struct {
				ToAddresses []string `json:"ToAddresses"`
			} `json:"Destination"`
		}
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)

		s.mu.Lock()
		s.sent = append(s.sent, body.Destination.ToAddresses[0])
		s.mu.Unlock()

		time.Sleep(delay)
		_, _ = w.Write([]byte(`{"MessageId":"ses-1"}`))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *slowSES) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sent)
}

func (s *slowSES) counts() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for _, addr := range s.sent {
		out[addr]++
	}
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestKilledMidBatchResumesWithoutResendingHandled(t *testing.T) {
	if testing.Short() {
		t.Skip("crash test runs a child process")
	}

	recipients := make([]string, 10)
	for i := range recipients {
		recipients[i] = fmt.Sprintf("r%02d@example.test", i)
	}

	ses := newSlowSES(t, 150*time.Millisecond)
	dir := t.TempDir()
	sp, err := spool.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const id = "crash-batch"
	if err := sp.Put(id, spool.Record{
		Domain: "example.test",
		Batch: payload.Batch{
			From:       "hello@example.test",
			Recipients: recipients,
			Subject:    "s",
			HTML:       "<p>x</p>",
		},
	}); err != nil {
		t.Fatal(err)
	}

	child := exec.Command(os.Args[0], "-test.run=^TestCrashHelper$")
	child.Env = append(os.Environ(),
		crashHelperEnv+"=1",
		"GMP_SES_URL="+ses.srv.URL,
		"GMP_SPOOL_DIR="+dir,
	)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the child to start sending", func() bool { return ses.total() >= 4 })
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()

	handledAtCrash, err := sp.Handled(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(handledAtCrash) == 0 {
		t.Fatal("no recipients were recorded as handled before the crash")
	}

	r, err := NewRelay(testClient(ses.srv.URL), Options{
		Concurrency:  1,
		BatchWorkers: 1,
		Spool:        sp,
	})
	if err != nil {
		t.Fatal(err)
	}
	drained(t, r)

	counts := ses.counts()
	for _, addr := range recipients {
		if counts[addr] == 0 {
			t.Errorf("never delivered: %s", addr)
		}
	}
	for addr := range handledAtCrash {
		if counts[addr] != 1 {
			t.Errorf("handled before the crash but sent %d times: %s", counts[addr], addr)
		}
	}
	duplicates := 0
	for _, n := range counts {
		if n > 1 {
			duplicates += n - 1
		}
	}
	if duplicates > 1 {
		t.Errorf("%d duplicate sends; only the one in-flight recipient may repeat", duplicates)
	}
	if n := pendingCount(t, dir); n != 0 {
		t.Errorf("pending batches after resume = %d, want 0", n)
	}
}
