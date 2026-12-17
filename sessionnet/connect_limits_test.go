package sessionnet_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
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

func TestConnectFromOneSourceIsBucketed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	relay.ProxyHops = 2
	relay.ConnectBurst = 3
	relay.ConnectRate = time.Hour
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "conbkt", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	echoServer(t, ln)

	var xff string
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: relay.Addr()})
	director := proxy.Director               //nolint:staticcheck // these tests rely on the Director path appending to X-Forwarded-For
	proxy.Director = func(r *http.Request) { //nolint:staticcheck // same as the line above
		director(r)
		r.Header.Set("X-Forwarded-For", xff)
	}
	front := httptest.NewServer(proxy)
	defer front.Close()
	wsURL := "ws" + strings.TrimPrefix(front.URL, "http") + sessionnet.RelayPath

	var limited int
	xff = "203.0.113.20"
	for i := 0; i < 12; i++ {
		c, err := dialRelayRaw(ctx, wsURL, "conbkt", "git")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(c, "clubhouse-relay/1 connect conbkt git\n"); err != nil {
			_ = c.Close()
			t.Fatal(err)
		}
		line := readLine(t, c)
		_ = c.Close()
		if line == "rate-limited" {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("unlimited connects from one source were accepted — connect is still unbucketed")
	}
}

func TestABrowserOriginIsRefusedOnUpgrade(t *testing.T) {
	relay := startRelay(t)
	ctx := context.Background()
	wsURL := "ws://" + relay.Addr() + sessionnet.RelayPath + "/origin/git"

	c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader:      http.Header{"Origin": []string{"https://evil.example"}},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err == nil {
		_ = c.Close(websocket.StatusNormalClosure, "")
		t.Fatal("a WebSocket upgrade carrying a browser Origin was accepted")
	}
}

func TestAClientWithNoOriginStillConnects(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "origok", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{Relay: relay.Addr(), PIN: "origok", Key: key}
	if err := echo(t, ctx, d, "git", "no-origin"); err != nil {
		t.Fatalf("Go client with no Origin must still connect: %v", err)
	}
}

func TestAKnownSourceStillConnectsAfterTheBucketIsEmpty(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	relay.ProxyHops = 2
	relay.ConnectBurst = 1
	relay.ConnectRate = time.Hour
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	var xff string
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: relay.Addr()})
	director := proxy.Director               //nolint:staticcheck // these tests rely on the Director path appending to X-Forwarded-For
	proxy.Director = func(r *http.Request) { //nolint:staticcheck // same as the line above
		director(r)
		r.Header.Set("X-Forwarded-For", xff)
	}
	front := httptest.NewServer(proxy)
	defer front.Close()
	wsURL := "ws" + strings.TrimPrefix(front.URL, "http") + sessionnet.RelayPath

	xff = "203.0.113.10"
	ctrl, err := dialRelayRaw(ctx, wsURL, "known1", "git")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(ctrl, "clubhouse-relay/1 register known1 git\n"); err != nil {
		t.Fatal(err)
	}
	if got := readLine(t, ctrl); got != "ok" {
		t.Fatalf("register: %q", got)
	}
	_ = ctrl.Close()
	time.Sleep(50 * time.Millisecond)

	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "known1", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	echoServer(t, ln)

	xff = "203.0.113.20"
	for i := 0; i < 4; i++ {
		c, err := dialRelayRaw(ctx, wsURL, "known1", "git")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(c, "clubhouse-relay/1 connect known1 git\n")
		_ = readLine(t, c)
		_ = c.Close()
	}
	c, err := dialRelayRaw(ctx, wsURL, "known1", "git")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(c, "clubhouse-relay/1 connect known1 git\n")
	if got := readLine(t, c); got != "rate-limited" {
		_ = c.Close()
		t.Fatalf("stranger after burst = %q, want rate-limited", got)
	}
	_ = c.Close()

	xff = "203.0.113.10"
	c, err = dialRelayRaw(ctx, wsURL, "known1", "git")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(c, "clubhouse-relay/1 connect known1 git\n")
	if got := readLine(t, c); got != "ok" {
		_ = c.Close()
		t.Fatalf("known source after empty bucket = %q, want ok", got)
	}
	_ = c.Close()
}

func TestPerPinSpliceCeilingRefusesCleanly(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	relay.MaxSplicesPerPin = 2
	relay.ConnectBurst = 100
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	ctrl, err := dialRelayRaw(ctx, relay.URL(), "pinmax", "git")
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()
	if _, err := fmt.Fprintf(ctrl, "clubhouse-relay/1 register pinmax git\n"); err != nil {
		t.Fatal(err)
	}
	if got := readLine(t, ctrl); got != "ok" {
		t.Fatalf("register: %q", got)
	}

	var full int
	done := make(chan string, 6)
	for i := 0; i < 6; i++ {
		go func() {
			c, err := dialRelayRaw(ctx, relay.URL(), "pinmax", "git")
			if err != nil {
				done <- "err"
				return
			}
			defer c.Close()
			_, _ = fmt.Fprintf(c, "clubhouse-relay/1 connect pinmax git\n")
			_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
			line, err := bufio.NewReader(c).ReadString('\n')
			if err != nil {
				done <- "err"
				return
			}
			done <- strings.TrimSpace(line)
		}()
	}
	for i := 0; i < 6; i++ {
		if <-done == "full" {
			full++
		}
	}
	if full == 0 {
		t.Fatal("per-pin splice ceiling never refused")
	}
}

func TestHealthzIsRateLimitedKeepsLivenessCheap(t *testing.T) {
	relay := startRelay(t)
	var limited int
	for i := 0; i < 250; i++ {
		resp, err := http.Get("http://" + relay.Addr() + "/healthz")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("/healthz never rate-limited — still a liveness amplifier")
	}
	resp, err := http.Get("http://" + relay.Addr() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
}

func TestLiveTunnelCeilingRefusesANewRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	relay.MaxLiveTunnels = 1
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	first, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "tun001", Service: "git", Key: sessionnet.NewKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	second, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "tun002", Service: "git", Key: sessionnet.NewKey(),
	})
	if err == nil {
		_ = second.Close()
		t.Fatal("second live tunnel should hit the global ceiling")
	}
}

func dialRelayRaw(ctx context.Context, base, pin, service string) (interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
}, error) {
	wsURL, err := sessionnet.RelayDialURL(base, pin, service)
	if err != nil {
		return nil, err
	}
	c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, err
	}
	return websocket.NetConn(ctx, c, websocket.MessageBinary), nil
}

func readLine(t *testing.T, r interface {
	io.Reader
	SetReadDeadline(time.Time) error
}) string {
	t.Helper()
	_ = r.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatalf("read line: %v", err)
	}
	return strings.TrimSpace(line)
}
