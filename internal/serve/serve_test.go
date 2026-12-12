package serve

import (
	"context"
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

func sigtermAfter(d time.Duration) {
	time.AfterFunc(d, func() { _ = syscall.Kill(syscall.Getpid(), syscall.SIGTERM) })
}

func TestRunShutsDownAfterSigtermWithDrainDeadline(t *testing.T) {
	var hadDeadline bool
	drain := func(ctx context.Context) bool {
		_, hadDeadline = ctx.Deadline()
		return true
	}

	sigtermAfter(200 * time.Millisecond)
	err := Run(freeAddr(t), http.NotFoundHandler(), time.Second, drain)
	if err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	if !hadDeadline {
		t.Error("drain ran without a deadline")
	}
}

func TestRunDoesNotFailWhenBatchesAreLeftOnDisk(t *testing.T) {
	drain := func(context.Context) bool { return false }

	sigtermAfter(200 * time.Millisecond)
	if err := Run(freeAddr(t), http.NotFoundHandler(), time.Second, drain); err != nil {
		t.Fatalf("Run = %v, want nil: batches left on disk resume on the next start", err)
	}
}
