package telemetry_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

type ingest struct {
	*httptest.Server
	mu      sync.Mutex
	batches [][]telemetry.Envelope
	entered chan struct{}
	block   chan struct{}
}

func newIngest(t *testing.T, block chan struct{}) *ingest {
	t.Helper()
	ig := &ingest{entered: make(chan struct{}, 64), block: block}
	ig.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var batch []telemetry.Envelope
		if err := json.Unmarshal(body, &batch); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		ig.mu.Lock()
		ig.batches = append(ig.batches, batch)
		ig.mu.Unlock()
		select {
		case ig.entered <- struct{}{}:
		default:
		}
		if ig.block != nil {
			select {
			case <-ig.block:
			case <-r.Context().Done():
			}
		}
		w.WriteHeader(200)
	}))
	t.Cleanup(ig.Close)
	return ig
}

func (ig *ingest) landed() [][]telemetry.Envelope {
	ig.mu.Lock()
	defer ig.mu.Unlock()
	out := make([][]telemetry.Envelope, len(ig.batches))
	copy(out, ig.batches)
	return out
}

func TestEmitNeverWaitsOnAHungIngest(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	ig := newIngest(t, block)

	em := telemetry.New(telemetry.Config{
		URL: ig.URL, Key: "k", Service: "control", Timeout: 150 * time.Millisecond,
	})
	defer em.Close()

	start := time.Now()
	for i := 0; i < 200; i++ {
		em.Emit("control.request.open", telemetry.Event{PIN: "abc123"})
	}
	if d := time.Since(start); d > 250*time.Millisecond {
		t.Fatalf("200 emits took %v against a hung ingest — Emit is on the caller's latency path", d)
	}

	deadline := time.After(5 * time.Second)
	seen := 0
	for seen < 2 {
		select {
		case <-ig.entered:
			seen++
		case <-deadline:
			t.Fatalf("only %d POST(s) reached the hung ingest — the emitter never gave up on its timeout", seen)
		}
	}
}

func TestOverflowDropsOldestAndTheCountRidesTheNextBatch(t *testing.T) {
	var logbuf bytes.Buffer
	prev := logx.SetOutput(&logbuf)
	defer logx.SetOutput(prev)

	block := make(chan struct{})
	ig := newIngest(t, block)

	em := telemetry.New(telemetry.Config{
		URL: ig.URL, Key: "k", Service: "control",
		QueueDepth: 4, BatchSize: 4, Timeout: 5 * time.Second,
	})
	defer em.Close()

	em.Emit("first", telemetry.Event{})
	select {
	case <-ig.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first batch never reached the ingest")
	}

	for i := 1; i <= 10; i++ {
		em.Emit("e"+string(rune('0'+i%10)), telemetry.Event{Component: "c"})
	}
	if got := em.Dropped(); got != 6 {
		t.Fatalf("dropped = %d, want 6 (10 emitted into a queue of 4)", got)
	}

	close(block)
	deadline := time.After(5 * time.Second)
	var second []telemetry.Envelope
	for second == nil {
		select {
		case <-time.After(10 * time.Millisecond):
			for _, b := range ig.landed()[1:] {
				second = b
				break
			}
		case <-deadline:
			t.Fatal("the batch after the overflow never landed")
		}
	}
	if len(second) != 4 {
		t.Fatalf("batch size %d, want 4: %+v", len(second), second)
	}
	want := []string{"e7", "e8", "e9", "e0"}
	for i, env := range second {
		if env.Name != want[i] {
			t.Fatalf("survivor %d is %q, want %q (drop-oldest keeps the newest)", i, env.Name, want[i])
		}
	}
	if second[0].Dropped != 6 {
		t.Fatalf("dropped count on the landed batch = %d, want 6", second[0].Dropped)
	}
	if em.Dropped() != 0 {
		t.Fatalf("dropped count not cleared after it rode a batch: %d", em.Dropped())
	}
	if !strings.Contains(logbuf.String(), "dropped 6") {
		t.Fatalf("the drop never reached logx — a gap must be visible as a gap:\n%s", logbuf.String())
	}
}

func TestThereIsNoAnonymousEmit(t *testing.T) {
	ig := newIngest(t, nil)
	em := telemetry.New(telemetry.Config{URL: ig.URL, Key: "k", Service: "control", Timeout: time.Second})
	em.Emit("", telemetry.Event{PIN: "abc123"})
	em.Emit("control.request.open", telemetry.Event{PIN: "abc123"})
	em.Close()

	var all []telemetry.Envelope
	for _, b := range ig.landed() {
		all = append(all, b...)
	}
	for _, env := range all {
		if env.Name == "" {
			t.Fatal("an envelope with no event name reached the ingest")
		}
	}
	if len(all) != 1 || all[0].Name != "control.request.open" {
		t.Fatalf("landed = %+v, want only the named emission", all)
	}
}

func TestAnEmitterWithNoURLMakesNoRequests(t *testing.T) {
	em := telemetry.New(telemetry.Config{Service: "client"})
	defer em.Close()
	if em.Enabled() {
		t.Fatal("an emitter with no URL reports enabled")
	}
	for i := 0; i < 100; i++ {
		em.Emit("client.log", telemetry.Event{Body: "hello"})
	}
	if em.Dropped() != 0 {
		t.Fatalf("a disabled emitter counted %d drops — it should not be queueing at all", em.Dropped())
	}
}

func TestBodyCaptureCapsAtSixtyFourKiB(t *testing.T) {
	c := telemetry.NewBodyCapture()
	chunk := bytes.Repeat([]byte("x"), 1<<20)
	for i := 0; i < 64; i++ {
		if _, err := c.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(c.String()); got != telemetry.MaxBodyBytes {
		t.Fatalf("captured %d bytes, want the %d cap", got, telemetry.MaxBodyBytes)
	}
	if cap([]byte(c.String())) > 4*telemetry.MaxBodyBytes {
		t.Fatalf("capture buffer grew to %d — memory must not scale with the body", cap([]byte(c.String())))
	}
	if !c.Truncated() {
		t.Fatal("truncated flag not set on an over-cap body")
	}
	if c.Total() != 64<<20 {
		t.Fatalf("total = %d, want the full 64 MiB seen", c.Total())
	}

	small := telemetry.NewBodyCapture()
	_, _ = small.Write([]byte(`{"pin":"abc123"}`))
	if small.Truncated() || small.String() != `{"pin":"abc123"}` {
		t.Fatalf("small body mangled: %q truncated=%v", small.String(), small.Truncated())
	}
}
