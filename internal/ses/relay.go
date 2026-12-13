package ses

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	netmail "net/mail"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/spool"
	"github.com/wneessen/go-mail"
)

const maxAttempts = 4

type Options struct {
	MailFrom     string
	Concurrency  int
	SendRate     float64
	BatchWorkers int
	Spool        *spool.Spool
}

type outcome int

const (
	sent outcome = iota
	failed
	interrupted
)

type Relay struct {
	client  *Client
	opts    Options
	pace    *pacer
	fifo    *fifo
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	closed  bool
	pending sync.WaitGroup
}

func NewRelay(client *Client, opts Options) (*Relay, error) {
	ids, err := opts.Spool.Pending()
	if err != nil {
		return nil, fmt.Errorf("reading queue: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	r := &Relay{
		client: client,
		opts:   opts,
		pace:   newPacer(opts.SendRate),
		fifo:   newFIFO(),
		ctx:    ctx,
		cancel: cancel,
	}
	for _, id := range ids {
		r.pending.Add(1)
		r.fifo.push(id)
	}
	if len(ids) > 0 {
		slog.Info("resuming batches from disk", "count", len(ids))
	}
	for range max(1, opts.BatchWorkers) {
		go r.work()
	}
	return r, nil
}

func (r *Relay) Submit(_ context.Context, domain string, b payload.Batch) (int, any) {
	if b.From == "" {
		b.From = r.opts.MailFrom
	}
	if b.From == "" {
		return http.StatusBadRequest, map[string]string{"message": "no from address, and MAIL_FROM is unset"}
	}
	if len(b.Recipients) == 0 {
		return http.StatusBadRequest, map[string]string{"message": "no recipients"}
	}

	id := newID()
	if !r.accept() {
		return http.StatusServiceUnavailable, map[string]string{"message": "relay is shutting down; retry later"}
	}
	if err := r.opts.Spool.Put(id, spool.Record{Domain: domain, Batch: b}); err != nil {
		r.pending.Done()
		slog.Error("could not store batch", "domain", domain, "err", err)
		return http.StatusServiceUnavailable, map[string]string{"message": "could not store batch; retry later"}
	}
	r.fifo.push(id)

	slog.Info("batch stored", "id", id, "domain", domain, "recipients", len(b.Recipients))
	return http.StatusOK, map[string]string{
		"id":      "<" + id + "@" + domain + ">",
		"message": "Queued. Thank you.",
	}
}

func (r *Relay) accept() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	r.pending.Add(1)
	return true
}

func (r *Relay) Drain(ctx context.Context) bool {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()

	done := make(chan struct{})
	go func() {
		r.pending.Wait()
		close(done)
	}()

	select {
	case <-done:
		r.cancel()
		return true
	case <-ctx.Done():
		slog.Warn("batches left on disk for the next start", "queued", r.fifo.len())
		r.cancel()
		return false
	}
}

func (r *Relay) work() {
	for {
		id, ok := r.fifo.pop(r.ctx)
		if !ok {
			return
		}
		r.run(id)
	}
}

func (r *Relay) run(id string) {
	defer r.pending.Done()

	rec, err := r.opts.Spool.Load(id)
	if errors.Is(err, spool.ErrCorrupt) {
		slog.Error("corrupt batch moved aside", "id", id, "err", err)
		if qErr := r.opts.Spool.Quarantine(id); qErr != nil {
			slog.Error("could not move corrupt batch aside", "id", id, "err", qErr)
		}
		return
	}
	if err != nil {
		slog.Error("unreadable batch left on disk", "id", id, "err", err)
		return
	}
	handled, err := r.opts.Spool.Handled(id)
	if err != nil {
		slog.Error("unreadable progress left on disk", "id", id, "err", err)
		return
	}

	delivered, complete := r.deliverAll(id, rec.Batch, handled)
	if complete {
		if err := r.opts.Spool.Remove(id); err != nil {
			slog.Error("could not clear finished batch", "id", id, "err", err)
		}
	}
	slog.Info("batch done", "id", id, "domain", rec.Domain, "delivered", delivered,
		"recipients", len(rec.Batch.Recipients), "complete", complete)
}

func (r *Relay) deliverAll(id string, b payload.Batch, handled map[string]bool) (int, bool) {
	type job struct {
		ref  string
		addr string
	}
	jobs := make(chan job)
	var delivered atomic.Int64
	var incomplete atomic.Bool

	blocked, err := r.opts.Spool.Suppressed(b.Recipients)
	if err != nil {
		slog.Error("could not read suppressions", "id", id, "err", err)
		return 0, false
	}

	var workers sync.WaitGroup
	for range max(1, min(r.opts.Concurrency, len(b.Recipients))) {
		workers.Go(func() {
			for j := range jobs {
				if blocked[spool.NormalizeAddress(j.addr)] {
					slog.Info("skipped suppressed recipient", "ref", j.ref)
					if err := r.opts.Spool.MarkHandled(id, j.addr); err != nil {
						slog.Error("could not record outcome", "ref", j.ref, "err", err)
						incomplete.Store(true)
					}
					continue
				}
				m := b.Message(j.addr)
				out, sesID := r.deliver(j.ref, m)
				switch out {
				case sent:
					delivered.Add(1)
					if err := r.opts.Spool.MarkDelivered(id, j.addr, sesID, b.EmailID); err != nil {
						slog.Error("could not record outcome", "ref", j.ref, "err", err)
						incomplete.Store(true)
					}
				case interrupted:
					incomplete.Store(true)
					continue
				default:
					if err := r.opts.Spool.MarkHandled(id, j.addr); err != nil {
						slog.Error("could not record outcome", "ref", j.ref, "err", err)
						incomplete.Store(true)
					}
				}
			}
		})
	}

	seen := map[string]bool{}
	for i, addr := range b.Recipients {
		if handled[addr] || seen[addr] {
			continue
		}
		seen[addr] = true
		jobs <- job{ref: fmt.Sprintf("%s/%d", id, i+1), addr: addr}
	}
	close(jobs)
	workers.Wait()

	return int(delivered.Load()), !incomplete.Load()
}

func (r *Relay) deliver(ref string, m payload.Message) (outcome, string) {
	raw, err := build(m)
	if err != nil {
		slog.Error("build failed", "ref", ref)
		return failed, ""
	}

	for attempt := 1; ; attempt++ {
		if err := r.pace.wait(r.ctx); err != nil {
			return interrupted, ""
		}
		id, err := r.client.SendRaw(r.ctx, m.From, m.To, raw)
		if err == nil {
			return sent, id
		}
		if r.ctx.Err() != nil {
			return interrupted, ""
		}
		if attempt >= maxAttempts || !retryable(err) {
			slog.Warn("send failed", "ref", ref, "attempts", attempt, "failure", failureKind(err))
			return failed, ""
		}

		select {
		case <-time.After(time.Duration(500<<(attempt-1)) * time.Millisecond):
		case <-r.ctx.Done():
			return interrupted, ""
		}
	}
}

func failureKind(err error) string {
	if sendErr, ok := errors.AsType[*SendError](err); ok {
		return fmt.Sprintf("ses status %d", sendErr.Status)
	}
	return "transport error"
}

func retryable(err error) bool {
	if sendErr, ok := errors.AsType[*SendError](err); ok {
		return sendErr.Retryable()
	}
	return true
}

type fifo struct {
	mu     sync.Mutex
	ids    []string
	notify chan struct{}
}

func newFIFO() *fifo {
	return &fifo{notify: make(chan struct{}, 1)}
}

func (q *fifo) push(id string) {
	q.mu.Lock()
	q.ids = append(q.ids, id)
	q.mu.Unlock()
	q.signal()
}

func (q *fifo) pop(ctx context.Context) (string, bool) {
	for {
		q.mu.Lock()
		if len(q.ids) > 0 {
			id := q.ids[0]
			q.ids = q.ids[1:]
			more := len(q.ids) > 0
			q.mu.Unlock()
			if more {
				q.signal()
			}
			return id, true
		}
		q.mu.Unlock()

		select {
		case <-q.notify:
		case <-ctx.Done():
			return "", false
		}
	}
}

func (q *fifo) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.ids)
}

func (q *fifo) signal() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func build(m payload.Message) ([]byte, error) {
	msg := mail.NewMsg(mail.WithNoDefaultUserAgent())
	if err := msg.From(m.From); err != nil {
		return nil, fmt.Errorf("from: %w", err)
	}
	if _, err := netmail.ParseAddress(m.To); err != nil {
		return nil, fmt.Errorf("to: %w", err)
	}
	msg.SetGenHeader(mail.Header(mail.HeaderTo), m.To)
	msg.Subject(m.Subject)

	switch {
	case m.Text != "" && m.HTML != "":
		msg.SetBodyString(mail.TypeTextPlain, m.Text)
		msg.AddAlternativeString(mail.TypeTextHTML, m.HTML)
	case m.HTML != "":
		msg.SetBodyString(mail.TypeTextHTML, m.HTML)
	default:
		msg.SetBodyString(mail.TypeTextPlain, m.Text)
	}

	if m.ReplyTo != "" {
		if err := msg.ReplyTo(m.ReplyTo); err != nil {
			return nil, fmt.Errorf("reply-to: %w", err)
		}
	}
	if m.MessageID == "" {
		m.MessageID = messageID(m.From)
	}
	msg.SetMessageIDWithValue(m.MessageID)
	for name, value := range m.Headers {
		msg.SetGenHeader(mail.Header(name), value)
	}
	for _, a := range m.Attachments {
		if err := msg.AttachReader(a.Filename, bytes.NewReader(a.Content),
			mail.WithFileContentType(mail.ContentType(a.ContentType))); err != nil {
			return nil, fmt.Errorf("attachment %s: %w", a.Filename, err)
		}
	}

	var buf bytes.Buffer
	if _, err := msg.WriteTo(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type pacer struct {
	mu       sync.Mutex
	interval time.Duration
	next     time.Time
}

func newPacer(perSecond float64) *pacer {
	if perSecond <= 0 {
		return &pacer{}
	}
	return &pacer{interval: time.Duration(float64(time.Second) / perSecond)}
}

func (p *pacer) wait(ctx context.Context) error {
	if p.interval == 0 {
		return nil
	}
	p.mu.Lock()
	now := time.Now()
	start := now
	if p.next.After(now) {
		start = p.next
	}
	p.next = start.Add(p.interval)
	p.mu.Unlock()

	d := start.Sub(now)
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func messageID(from string) string {
	domain := "localhost"
	if addr, err := netmail.ParseAddress(from); err == nil {
		if at := strings.LastIndexByte(addr.Address, '@'); at >= 0 && at < len(addr.Address)-1 {
			domain = addr.Address[at+1:]
		}
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:]) + "@" + domain
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
