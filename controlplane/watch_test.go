package controlplane_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestABlackholedStreamStopsBeingLive(t *testing.T) {
	blocked := make(chan struct{})
	t.Cleanup(func() { close(blocked) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		fmt.Fprintf(w, "event: session\ndata: %s\n\n", `{"session":{"pin":"blkhol"},"events":[]}`)
		w.(http.Flusher).Flush()
		select {
		case <-blocked:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)

	c := controlplane.NewClient(srv.URL)
	c.StreamSilentAfter = 300 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Watch(ctx, "blkhol")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c.StreamLive("blkhol") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !c.StreamLive("blkhol") {
		t.Fatal("stream never read live after a delivered frame")
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !c.StreamLive("blkhol") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("a silent stream still reads live — the degradation rule can never fire, " +
		"so floors stay at MirrorFloor and WantSnapshot stays at every 12th cycle")
}

func TestSilenceInsideTheWindowIsStillLive(t *testing.T) {
	if controlplane.StreamSilentAfter <= controlplane.SSEPingInterval {
		t.Fatalf("StreamSilentAfter (%s) must be comfortably longer than the server's ping (%s), "+
			"or a healthy idle stream reads dead between pings", controlplane.StreamSilentAfter, controlplane.SSEPingInterval)
	}
	if controlplane.StreamSilentAfter < 2*controlplane.SSEPingInterval {
		t.Fatalf("StreamSilentAfter (%s) leaves no margin for one dropped ping (%s)",
			controlplane.StreamSilentAfter, controlplane.SSEPingInterval)
	}
}

func TestUpdatesBeforeWatchStillStartsTheStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		for {
			fmt.Fprintf(w, "event: session\ndata: %s\n\n", `{"session":{"pin":"early1"},"events":[]}`)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}))
	t.Cleanup(srv.Close)

	c := controlplane.NewClient(srv.URL)
	updates := c.Updates("early1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Watch(ctx, "early1")

	select {
	case u := <-updates:
		if u.Session.PIN != "early1" {
			t.Fatalf("frame carried pin %q", u.Session.PIN)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Updates() before Watch() left the stream unstarted — no frame ever arrived")
	}
}
