package sessionnet_test

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func serveWithDirect(t *testing.T, ctx context.Context, relay, pin string, key sessionnet.Key) (net.Listener, string) {
	t.Helper()
	direct, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay, PIN: pin, Service: "git", Key: key,
		DirectListener: direct,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	echoServer(t, ln)
	addr := sessionnet.DirectAddr(ln)
	if addr == "" {
		t.Fatal("a holder with a direct listener published no direct address")
	}
	return ln, addr
}

func TestDirectDialSkipsTheRelayEntirely(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)
	var mu sync.Mutex
	var relayed int
	relay.OnBytes = func(b []byte) { mu.Lock(); relayed += len(b); mu.Unlock() }
	key := sessionnet.NewKey()

	ln, addr := serveWithDirect(t, ctx, relay.Addr(), "dirct1", key)
	defer ln.Close()

	logs := captureLogs(t)
	d := &sessionnet.Dialer{
		Relay: relay.Addr(), PIN: "dirct1", Key: key,
		Direct: func(string) string { return addr },
	}
	if err := echo(t, ctx, d, "git", "straight there"); err != nil {
		t.Fatalf("direct dial: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if relayed != 0 {
		t.Fatalf("the relay carried %d bytes for a directly reachable holder", relayed)
	}
	if got := logs.String(); !strings.Contains(got, "direct") || !strings.Contains(got, addr) {
		t.Fatalf("the chosen path must be logged with its address; got %q", got)
	}
	if got := sessionnet.LastPath("dirct1", "git"); !strings.HasPrefix(got, "direct ") {
		t.Fatalf("LastPath = %q, want a direct path for the monitor to surface", got)
	}
}

func TestUnreachableHolderFallsBackToTheRelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "dirct2", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := dead.Addr().String()
	_ = dead.Close()

	logs := captureLogs(t)
	d := &sessionnet.Dialer{
		Relay: relay.Addr(), PIN: "dirct2", Key: key,
		Direct: func(string) string { return deadAddr },
	}
	if err := echo(t, ctx, d, "git", "the long way"); err != nil {
		t.Fatalf("fallback to the relay: %v", err)
	}
	if got := logs.String(); !strings.Contains(got, "relay") {
		t.Fatalf("the relay path must be logged too; got %q", got)
	}
	if got := sessionnet.LastPath("dirct2", "git"); !strings.HasPrefix(got, "relay ") {
		t.Fatalf("LastPath = %q, want a relay path", got)
	}
}

func TestReachableHolderWithABadKeyDoesNotFallBackToTheRelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)
	var mu sync.Mutex
	var relayed int
	relay.OnBytes = func(b []byte) { mu.Lock(); relayed += len(b); mu.Unlock() }

	ln, addr := serveWithDirect(t, ctx, relay.Addr(), "dirct3", sessionnet.NewKey())
	defer ln.Close()

	d := &sessionnet.Dialer{
		Relay: relay.Addr(), PIN: "dirct3", Key: sessionnet.NewKey(),
		Direct: func(string) string { return addr },
	}
	c, err := d.Dial(ctx, "git")
	if err == nil {
		c.Close()
		t.Fatal("a reachable holder accepted the wrong session key")
	}
	if !strings.Contains(err.Error(), "handshake") {
		t.Fatalf("want a handshake failure surfaced from the direct path, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if relayed != 0 {
		t.Fatal("a handshake failure on a reachable holder silently retried via the relay")
	}
}
