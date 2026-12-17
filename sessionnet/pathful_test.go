package sessionnet_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestEveryDialNamesTheSessionInTheURL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)

	var mu sync.Mutex
	var paths []string
	origin, err := url.Parse("http://" + relay.Addr())
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(origin)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		proxy.ServeHTTP(w, r)
	}))
	defer front.Close()
	relayURL := "ws" + strings.TrimPrefix(front.URL, "http") + sessionnet.RelayPath

	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relayURL, PIN: "path01", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{Relay: relayURL, PIN: "path01", Key: key}
	if err := echo(t, ctx, d, "git", "hello"); err != nil {
		t.Fatalf("echo over the session network: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(paths) < 3 {
		t.Fatalf("expected register, connect and accept upgrades; saw %v", paths)
	}
	want := sessionnet.RelayPath + "/path01/git"
	for _, p := range paths {
		if p != want {
			t.Fatalf("upgrade path = %q, want %q (all of %v)", p, want, paths)
		}
	}
}

func TestABareRelayPathDialIsRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	relay := startRelay(t)

	_, _, err := websocket.Dial(ctx, "ws://"+relay.Addr()+sessionnet.RelayPath,
		&websocket.DialOptions{CompressionMode: websocket.CompressionDisabled})
	if err == nil {
		t.Fatal("a bare /relay/v1 upgrade must be refused")
	}
}

func TestRelayDialURLNamesThePinAndService(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"127.0.0.1:7778", "ws://127.0.0.1:7778/relay/v1/abc123/git"},
		{"wss://relay.example/relay/v1", "wss://relay.example/relay/v1/abc123/git"},
		{"wss://relay.example/relay/v1/", "wss://relay.example/relay/v1/abc123/git"},
	} {
		got, err := sessionnet.RelayDialURL(tc.in, "abc123", "git")
		if err != nil {
			t.Fatalf("RelayDialURL(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("RelayDialURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNonLoopbackPlainWSIsRefused(t *testing.T) {
	_, err := sessionnet.NormalizeRelayURL("ws://relay.example.com:7778/relay/v1")
	if err == nil {
		t.Fatal("a public ws:// relay address must be refused, not warned about")
	}
	if !strings.Contains(err.Error(), "wss://") {
		t.Fatalf("the refusal must name the fix; got %v", err)
	}
	if _, err := sessionnet.RelayDialURL("ws://relay.example.com:7778/relay/v1", "abc123", "git"); err == nil {
		t.Fatal("RelayDialURL must refuse it too — every dial goes through it")
	}
}

func TestLoopbackAndPrivatePlainWSStillWork(t *testing.T) {
	for _, addr := range []string{
		"127.0.0.1:7778",
		"ws://localhost:7778/relay/v1",
		"ws://172.20.0.3:7778/relay/v1",
		"ws://192.168.1.9:7778/relay/v1",
	} {
		if _, err := sessionnet.NormalizeRelayURL(addr); err != nil {
			t.Fatalf("NormalizeRelayURL(%q) must be allowed: %v", addr, err)
		}
	}
}
