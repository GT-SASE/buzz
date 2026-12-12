package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// heldRead is a read that waits until the test frees it, and counts the reads
// that started. The body it answers is its name.
type heldRead struct {
	started chan struct{}   // closed when the first read starts
	ctx     context.Context // the context of the first read, set before started closes
	release chan struct{}
	reads   atomic.Int32
	once    sync.Once
}

func newHeldRead(t *testing.T) *heldRead {
	h := &heldRead{started: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(h.free) // a test that fails leaves no read waiting
	return h
}

func (h *heldRead) render(ctx context.Context, _ time.Time) ([]byte, error) {
	if h.reads.Add(1) == 1 {
		h.ctx = ctx
		close(h.started)
	}
	<-h.release
	return []byte("feed"), nil
}

func (h *heldRead) free() { h.once.Do(func() { close(h.release) }) }

// call is what a call of a read returned.
type call struct {
	body []byte
	err  error
}

// askFeed makes the call on a goroutine of its own and answers on the channel.
func askFeed(ctx context.Context, get func(context.Context) ([]byte, error)) <-chan call {
	c := make(chan call, 1)
	go func() {
		body, err := get(ctx)
		c <- call{body, err}
	}()
	return c
}

// answeredBy is the call that must have come back by now. A call that waits for
// a read it has no time for never does, so it fails after a wait that no machine
// needs to answer.
func answeredBy(t *testing.T, what string, c <-chan call) call {
	t.Helper()
	select {
	case a := <-c:
		return a
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: still waiting", what)
		return call{}
	}
}

// A caller waits for the feed no longer than it has time for: one whose deadline
// passes is answered with that however long the read takes, and the read goes on
// for the callers still waiting.
func TestFeedMemoCallerLeavesWhenItsDeadlinePasses(t *testing.T) {
	h := newHeldRead(t)
	m := newFeedMemo(h.render, time.Hour, feedClock)

	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	begun := time.Now()
	a := answeredBy(t, "the caller with a deadline of 20 ms", askFeed(short, m.get))
	if !errors.Is(a.err, context.DeadlineExceeded) || a.body != nil {
		t.Fatalf("the caller whose deadline passed got %q, %v; want DeadlineExceeded", a.body, a.err)
	}
	if took := time.Since(begun); took > 2*time.Second {
		t.Errorf("it left after %v, want about 20 ms", took)
	}

	<-h.started // the read goes on without it
	b := askFeed(t.Context(), m.get)
	h.free()
	if r := answeredBy(t, "the caller with no deadline", b); r.err != nil || string(r.body) != "feed" {
		t.Errorf("the caller with no deadline got %q, %v; want the feed", r.body, r.err)
	}
}

// The caller that started the read may be the one who hangs up. The read is
// still the one the next callers share, and the feed it reads is kept: a second
// caller gets the body and the load ran once.
func TestFeedMemoReadOfACallerThatHungUpIsSharedAndKept(t *testing.T) {
	h := newHeldRead(t)
	m := newFeedMemo(h.render, time.Hour, feedClock)

	ctx, hangUp := context.WithCancel(t.Context())
	first := askFeed(ctx, m.get)
	<-h.started
	hangUp()
	if r := answeredBy(t, "the caller that hung up", first); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("the caller that hung up got %q, %v; want Canceled", r.body, r.err)
	}
	if err := h.ctx.Err(); err != nil {
		t.Fatalf("the read ended with its caller: its context is %v", err)
	}
	if _, ok := h.ctx.Deadline(); !ok {
		t.Error("the read has no deadline of its own")
	}

	second := askFeed(t.Context(), m.get)
	h.free()
	if r := answeredBy(t, "the second caller", second); r.err != nil || string(r.body) != "feed" {
		t.Fatalf("the second caller got %q, %v; want the feed", r.body, r.err)
	}
	if body, err := m.get(t.Context()); err != nil || string(body) != "feed" {
		t.Errorf("a call inside the ttl got %q, %v; want the feed kept", body, err)
	}
	if n := h.reads.Load(); n != 1 {
		t.Errorf("%d reads for three callers, want 1", n)
	}
}

// A read that nobody waits for any longer still ends and is kept: the memo is the
// read's to fill, not that of a caller that happened to wait.
func TestFeedMemoReadWithNobodyWaitingIsKept(t *testing.T) {
	h := newHeldRead(t)
	m := newFeedMemo(h.render, time.Hour, feedClock)

	ctx, hangUp := context.WithCancel(t.Context())
	alone := askFeed(ctx, m.get)
	<-h.started
	hangUp()
	answeredBy(t, "the only caller", alone)
	h.free()
	// The read cancels its own context as it returns, after it has kept its answer.
	select {
	case <-h.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the read of a caller that hung up never ended")
	}
	if body, err := m.get(t.Context()); err != nil || string(body) != "feed" || h.reads.Load() != 1 {
		t.Errorf("the next call got %q, %v after %d reads; want the feed kept", body, err, h.reads.Load())
	}
}

// The read runs where nothing can recover a panic in it, and a panic there would
// end the process: it comes back to the callers as an error, and is not kept.
func TestFeedMemoPanicInTheReadIsAnErrorForItsCallers(t *testing.T) {
	var reads atomic.Int32
	m := newFeedMemo(func(context.Context, time.Time) ([]byte, error) {
		if reads.Add(1) == 1 {
			panic("no such column")
		}
		return []byte("feed"), nil
	}, time.Hour, feedClock)

	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Errorf("a panic in the read reached its caller: %v", p)
			}
		}()
		body, err := m.get(t.Context())
		if err == nil || !strings.Contains(err.Error(), "no such column") || body != nil {
			t.Errorf("a read that panicked answered %q, %v; want an error that says why", body, err)
		}
	}()
	if body, err := m.get(t.Context()); err != nil || string(body) != "feed" || reads.Load() != 2 {
		t.Errorf("the call after it got %q, %v after %d reads; want a read of its own", body, err, reads.Load())
	}
}

// captureLog starts keeping what slog writes, and returns what it has written so far,
// one decoded line each.
func captureLog(t *testing.T) func() []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	var mu sync.Mutex
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&lockedWriter{&mu, &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		var lines []map[string]any
		for _, raw := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
			if len(raw) == 0 {
				continue
			}
			var line map[string]any
			if err := json.Unmarshal(raw, &line); err != nil {
				t.Fatalf("log line %q: %v", raw, err)
			}
			lines = append(lines, line)
		}
		return lines
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// serveUntilLeft serves one request on engine and has the caller hang up once
// waiting says the handler is waiting. It answers what was written, and how long
// the handler ran after the hang-up.
func serveUntilLeft(t *testing.T, engine http.Handler, target string, waiting func()) (*httptest.ResponseRecorder, time.Duration) {
	t.Helper()
	ctx, hangUp := context.WithCancel(t.Context())
	defer hangUp()
	rec := httptest.NewRecorder()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		engine.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody))
	}()
	waiting()
	left := time.Now()
	hangUp()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the handler still waits for the read, two seconds after its caller left")
	}
	return rec, time.Since(left)
}

// levelsOf is the log lines with msg, by level.
func levelsOf(lines []map[string]any, msg string) []string {
	var levels []string
	for _, line := range lines {
		if line["msg"] == msg {
			levels = append(levels, line["level"].(string))
		}
	}
	return levels
}

// A calendar app that hangs up while the feed is read is not waited for, and it
// is not a fault of ours: the handler ends with 499 (what Connect and the web's
// proxy answer for a caller that left), nothing a calendar could take for the
// feed, and a line at info, not the error of a feed that failed.
func TestEventsICSCallerThatLeavesIsNotWaitedForNorLoggedAsAnError(t *testing.T) {
	pool, _ := testdb.New(t)
	lock, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := lock.Exec(t.Context(), `LOCK TABLE buzz_event IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	logged := captureLog(t)

	engine := newEngine(build{}, nil)
	mountEventsICS(engine, pool, feedOrigin, feedClock)
	rec, took := serveUntilLeft(t, engine, eventsICSPath, func() {
		var waiting bool
		for end := time.Now().Add(5 * time.Second); !waiting && time.Now().Before(end); time.Sleep(time.Millisecond) {
			err := pool.QueryRow(t.Context(),
				`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
			if err != nil {
				t.Error(err)
				return
			}
		}
		if !waiting {
			t.Error("the read of the feed never waited for the lock")
		}
	})

	if took > time.Second {
		t.Errorf("the handler ended %v after its caller left", took)
	}
	if rec.Code != 499 {
		t.Errorf("status = %d, want 499", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if strings.Contains(rec.Header().Get("Content-Type"), "calendar") || rec.Header().Get("Content-Disposition") != "" {
		t.Errorf("a caller that left was answered as the feed: %v", rec.Header())
	}
	if got := levelsOf(logged(), "events feed failed"); len(got) != 0 {
		t.Errorf("a caller that left logged the feed as failed at %v", got)
	}
	if got := levelsOf(logged(), "caller left"); len(got) != 1 || got[0] != "INFO" {
		t.Errorf("the log has %v for the caller that left, want one INFO", got)
	}
}
