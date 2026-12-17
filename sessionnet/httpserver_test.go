package sessionnet_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestAnHTTPServerOnTheSessionNetworkAnswersEveryRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "abc123", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()

	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		fmt.Fprintf(w, "answered %s\n", r.URL.Path)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	var dials atomic.Int64
	d := &sessionnet.Dialer{Relay: relay.Addr(), PIN: "abc123", Key: key}
	cl := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dials.Add(1)
			return d.Dial(ctx, "git")
		},
	}}

	const n = 8
	for i := 0; i < n; i++ {
		path := fmt.Sprintf("/req/%d", i)
		resp, err := cl.Get("http://session.invalid" + path)
		if err != nil {
			t.Fatalf("request %d: %v — the holder's http.Server destroyed its own connection when net/http aborted its background read", i, err)
		}
		body, rerr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if rerr != nil {
			t.Fatalf("request %d: reading the body: %v", i, rerr)
		}
		if want := "answered " + path + "\n"; string(body) != want {
			t.Fatalf("request %d: got %q, want %q", i, body, want)
		}
	}
	if got := dials.Load(); got != 1 {
		t.Fatalf("%d requests took %d session connections, want 1 — the holder is destroying each connection as it answers on it", n, got)
	}
}

func TestAReadDeadlineDoesNotDestroyASessionConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "abc123", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{Relay: relay.Addr(), PIN: "abc123", Key: key}
	c, err := d.Dial(ctx, "git")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	blocked := make(chan error, 1)
	go func() {
		buf := make([]byte, 16)
		_, err := c.Read(buf)
		blocked <- err
	}()
	time.Sleep(50 * time.Millisecond)
	_ = c.SetReadDeadline(time.Now().Add(-time.Hour))
	select {
	case err := <-blocked:
		if !isTimeout(err) {
			t.Fatalf("read returned %v, want a timeout", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an expired read deadline did not interrupt the pending read")
	}

	_ = c.SetReadDeadline(time.Time{})
	if _, err := io.WriteString(c, "still here\n"); err != nil {
		t.Fatalf("write after the deadline: %v", err)
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	got := make([]byte, len("still here\n"))
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatalf("read after the deadline: %v — the connection did not survive it", err)
	}
	if string(got) != "still here\n" {
		t.Fatalf("read %q after the deadline", got)
	}
}

func isTimeout(err error) bool {
	var te interface{ Timeout() bool }
	if errors.As(err, &te) {
		return te.Timeout()
	}
	return false
}
