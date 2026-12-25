package telemetry

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type ingest struct {
	t       *testing.T
	mu      sync.Mutex
	got     []Envelope
	refuse  atomic.Int32
	cut     atomic.Int32
	status  atomic.Int32
	attempt atomic.Int32
	srv     *httptest.Server

	beforeRefusing func()
}

func newIngest(t *testing.T) *ingest {
	in := &ingest{t: t}
	in.status.Store(http.StatusServiceUnavailable)
	in.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in.attempt.Add(1)
		if in.cut.Load() != 0 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		if in.refuse.Load() != 0 {
			if in.beforeRefusing != nil {
				in.beforeRefusing()
			}
			w.WriteHeader(int(in.status.Load()))
			return
		}
		var batch []Envelope
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			t.Errorf("decode batch: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		in.mu.Lock()
		in.got = append(in.got, batch...)
		in.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(in.srv.Close)
	return in
}

func (in *ingest) names() []string {
	in.mu.Lock()
	defer in.mu.Unlock()
	out := make([]string, len(in.got))
	for i, e := range in.got {
		out[i] = e.Name
	}
	return out
}

func (in *ingest) envelopes() []Envelope {
	in.mu.Lock()
	defer in.mu.Unlock()
	return append([]Envelope(nil), in.got...)
}

func (in *ingest) waitFor(n int) []string {
	in.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got := in.names(); len(got) >= n {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	in.t.Fatalf("ingest received %v, want %d envelope(s)", in.names(), n)
	return nil
}

func (in *ingest) waitAttempts(n int32) {
	in.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if in.attempt.Load() >= n {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	in.t.Fatalf("ingest saw %d attempt(s), want at least %d", in.attempt.Load(), n)
}

func retryingEmitter(in *ingest, depth int) *Emitter {
	return New(Config{
		URL: in.srv.URL, Service: "test",
		QueueDepth: depth, BatchSize: 100,
		Timeout:  time.Second,
		RetryMin: 5 * time.Millisecond, RetryMax: 20 * time.Millisecond,
	})
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestABatchTheIngestRefusesIsRetriedNotDropped(t *testing.T) {
	in := newIngest(t)
	in.refuse.Store(1)
	em := retryingEmitter(in, 100)
	defer em.Close()

	em.Emit("a", Event{})
	em.Emit("b", Event{})
	in.waitAttempts(3)
	in.refuse.Store(0)

	if got := in.waitFor(2); !equal(got, []string{"a", "b"}) {
		t.Fatalf("ingest received %v, want [a b]", got)
	}
	if d := em.Dropped(); d != 0 {
		t.Fatalf("Dropped() = %d after the ingest came back, want 0", d)
	}
}

func TestATransportFailureIsRetried(t *testing.T) {
	in := newIngest(t)
	in.cut.Store(1)
	em := retryingEmitter(in, 100)
	defer em.Close()

	em.Emit("a", Event{})
	in.waitAttempts(2)
	in.cut.Store(0)

	if got := in.waitFor(1); !equal(got, []string{"a"}) {
		t.Fatalf("ingest received %v, want [a]", got)
	}
}

func TestARetriedBatchStaysAheadOfWhatWasEmittedDuringTheOutage(t *testing.T) {
	in := newIngest(t)
	in.refuse.Store(1)
	em := retryingEmitter(in, 100)
	defer em.Close()

	em.Emit("a", Event{})
	em.Emit("b", Event{})
	in.waitAttempts(2)
	em.Emit("c", Event{})
	em.Emit("d", Event{})
	in.waitAttempts(4)
	in.refuse.Store(0)

	if got := in.waitFor(4); !equal(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("ingest received %v, want [a b c d]", got)
	}
}

func TestAnOutageLongerThanTheQueueDropsTheOldestAndCountsThem(t *testing.T) {
	in := newIngest(t)
	in.refuse.Store(1)
	em := retryingEmitter(in, 3)
	defer em.Close()

	em.Emit("a", Event{})
	in.waitAttempts(2)
	for _, n := range []string{"b", "c", "d", "e"} {
		em.Emit(n, Event{})
	}
	in.waitAttempts(5)
	in.refuse.Store(0)

	got := in.waitFor(3)
	if !equal(got, []string{"c", "d", "e"}) {
		t.Fatalf("ingest received %v, want the newest three [c d e]", got)
	}
	if first := in.envelopes()[0]; first.Dropped != 2 {
		t.Fatalf("first delivered envelope reports dropped=%d, want 2", first.Dropped)
	}
}

func TestARefusalThatRetryingCannotFixStillDrops(t *testing.T) {
	in := newIngest(t)
	in.refuse.Store(1)
	in.status.Store(http.StatusBadRequest)
	em := retryingEmitter(in, 100)
	defer em.Close()

	em.Emit("a", Event{})
	in.waitAttempts(1)
	time.Sleep(60 * time.Millisecond)
	if n := in.attempt.Load(); n != 1 {
		t.Fatalf("a 400 was retried: %d attempts", n)
	}
	in.refuse.Store(0)
	em.Emit("b", Event{})
	if got := in.waitFor(1); !equal(got, []string{"b"}) {
		t.Fatalf("ingest received %v, want [b]", got)
	}
	if first := in.envelopes()[0]; first.Dropped != 1 {
		t.Fatalf("envelope after a dropped batch reports dropped=%d, want 1", first.Dropped)
	}
}

func TestCloseReturnsWhileTheIngestIsDown(t *testing.T) {
	in := newIngest(t)
	in.refuse.Store(1)
	em := New(Config{
		URL: in.srv.URL, Service: "test", BatchSize: 1,
		Timeout:  100 * time.Millisecond,
		RetryMin: 5 * time.Millisecond, RetryMax: 20 * time.Millisecond,
	})
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		em.Emit(n, Event{})
	}
	in.waitAttempts(3)

	done := make(chan struct{})
	go func() { em.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return while the ingest kept refusing")
	}
	if d := em.Dropped(); d != 5 {
		t.Fatalf("Dropped() = %d after closing with the ingest down, want 5", d)
	}
}

func TestCloseDeliversWhatIsQueuedWhenTheIngestIsUp(t *testing.T) {
	in := newIngest(t)
	in.refuse.Store(1)
	em := retryingEmitter(in, 100)
	em.Emit("a", Event{})
	in.waitAttempts(2)
	in.refuse.Store(0)
	em.Emit("b", Event{})
	em.Close()
	if got := in.names(); !equal(got, []string{"a", "b"}) {
		t.Fatalf("ingest received %v by Close, want [a b]", got)
	}
}

func TestCloseTriesOnceMoreWhenItInterruptsARefusedAttempt(t *testing.T) {
	in := newIngest(t)
	in.refuse.Store(1)
	refusing := make(chan struct{})
	in.beforeRefusing = func() { <-refusing }
	em := retryingEmitter(in, 100)
	em.Emit("a", Event{})
	in.waitAttempts(1)
	em.Emit("b", Event{})

	done := make(chan struct{})
	go func() { em.Close(); close(done) }()
	<-em.stop
	in.refuse.Store(0)
	close(refusing)
	<-done

	if got := in.names(); !equal(got, []string{"a", "b"}) {
		t.Fatalf("ingest received %v by Close, want [a b]", got)
	}
	if d := em.Dropped(); d != 0 {
		t.Fatalf("Dropped() = %d after Close delivered everything, want 0", d)
	}
}

func TestCloseDoesNotTryAHungIngestAgain(t *testing.T) {
	in := newIngest(t)
	in.refuse.Store(1)
	hung := make(chan struct{})
	in.beforeRefusing = func() { <-hung }
	defer close(hung)
	em := New(Config{
		URL: in.srv.URL, Service: "test", Timeout: time.Second,
		RetryMin: 5 * time.Millisecond, RetryMax: 20 * time.Millisecond,
	})
	em.Emit("a", Event{})
	in.waitAttempts(1)
	em.Emit("b", Event{})
	em.Close()

	if n := in.attempt.Load(); n != 1 {
		t.Fatalf("Close made %d attempts at a hung ingest, want only the one already under way", n)
	}
	if d := em.Dropped(); d != 2 {
		t.Fatalf("Dropped() = %d after closing with the ingest hung, want 2", d)
	}
}
