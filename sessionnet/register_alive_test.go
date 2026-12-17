package sessionnet_test

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestALiveHolderIsNotDisplacedByALaterRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "alive1", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatalf("legitimate holder: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{Relay: relay.Addr(), PIN: "alive1", Key: key}
	if err := echo(t, ctx, d, "git", "before"); err != nil {
		t.Fatalf("before squat: %v", err)
	}

	squat, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "alive1", Service: "git", Key: sessionnet.NewKey(),
	})
	if err == nil {
		_ = squat.Close()
		t.Fatal("a second registration displaced a ping-alive holder — squat still open")
	}
	if err := echo(t, ctx, d, "git", "still-here"); err != nil {
		t.Fatalf("incumbent stopped serving after a refused squat: %v", err)
	}
}

func TestADeadHolderCanBeReplacedAfterPingFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	hole := &blackholeDialer{}
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "dead01", Service: "git", Key: key,
		DialContext: hole.dial,
	})
	if err != nil {
		t.Fatalf("holder: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	hole.blackhole()

	deadline := time.Now().Add(75 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		next, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
			Relay: relay.Addr(), PIN: "dead01", Service: "git", Key: sessionnet.NewKey(),
		})
		if err == nil {
			_ = next.Close()
			return
		}
		last = err
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("a dead holder was never replaceable: %v", last)
}

func TestClosingALiveHolderLetsTheNextOwnerRegister(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)

	first, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "mig001", Service: "git", Key: sessionnet.NewKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Close()

	second, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "mig001", Service: "git", Key: sessionnet.NewKey(),
	})
	if err != nil {
		t.Fatalf("after the previous holder closed, register must succeed: %v", err)
	}
	_ = second.Close()
}

func TestARefusedDisplaceDoesNotEarnTheKnownSourceFreePass(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	relay.ProxyHops = 2
	relay.RegisterBurst = 1
	relay.RegisterRate = time.Hour
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	incumbent, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "free01", Service: "git", Key: sessionnet.NewKey(),
	})
	if err != nil {
		t.Fatalf("incumbent: %v", err)
	}
	defer incumbent.Close()

	var xff string
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: relay.Addr()})
	director := proxy.Director               //nolint:staticcheck // these tests rely on the Director path appending to X-Forwarded-For
	proxy.Director = func(r *http.Request) { //nolint:staticcheck // same as the line above
		director(r)
		r.Header.Set("X-Forwarded-For", xff)
	}
	front := httptest.NewServer(proxy)
	defer front.Close()

	register := func(pin, client string) string {
		t.Helper()
		xff = client
		wsURL := "ws" + strings.TrimPrefix(front.URL, "http") + sessionnet.RelayPath + "/" + pin + "/git"
		c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			CompressionMode: websocket.CompressionDisabled,
		})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		conn := websocket.NetConn(ctx, c, websocket.MessageBinary)
		defer conn.Close()
		if _, err := fmt.Fprintf(conn, "clubhouse-relay/1 register %s git\n", pin); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		return strings.TrimSpace(line)
	}

	if got := register("free01", "203.0.113.20"); got != "busy" {
		t.Fatalf("squatter reply = %q, want busy", got)
	}

	if got := register("free02", "203.0.113.20"); got != "ok" {
		t.Fatalf("squatter's first (only) token should land on a free pin: %q", got)
	}

	_ = incumbent.Close()
	time.Sleep(50 * time.Millisecond)
	if got := register("free01", "203.0.113.20"); got != "rate-limited" {
		t.Fatalf("after a refused displace the squatter must still face the bucket, got %q", got)
	}
}
