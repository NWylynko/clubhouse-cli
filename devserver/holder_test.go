package devserver_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func startRelay(t *testing.T) *sessionnet.Relay {
	t.Helper()
	r := sessionnet.NewRelay()
	r.AllowUnauthenticated = true
	if err := r.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start relay: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func fakeDevServer(t *testing.T, body string) int {
	t.Helper()
	return fakeDevServerOn(t, nil, body)
}

func fakeDevServerOn(t *testing.T, ln net.Listener, body string) int {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s host=%s", body, r.Host)
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_, _ = io.Copy(c, c)
	})
	srv := httptest.NewUnstartedServer(mux)
	if ln != nil {
		_ = srv.Listener.Close()
		srv.Listener = ln
	}
	srv.Start()
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	n, _ := strconv.Atoi(port)
	return n
}

func devLocalURL(t *testing.T, ctx context.Context, pin, relay string, key sessionnet.Key) string {
	t.Helper()
	url, err := sessionnet.LocalURL(ctx, sessionnet.FormatURL(pin, "dev", ""), relay, key, nil, nil)
	if err != nil {
		t.Fatalf("resolve the dev endpoint: %v", err)
	}
	return url
}

func TestDevServerIsReachableOverTheSessionNetwork(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	port := fakeDevServer(t, "hello from the dev server")

	h, err := devserver.StartHolder(ctx, devserver.HolderOptions{
		Relay: relay.Addr(), PIN: "dev001", Key: key, LocalPort: port,
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()
	if h.URL() != "club://dev001/dev" {
		t.Fatalf("published %q, want a session address naming the dev service", h.URL())
	}

	url := devLocalURL(t, ctx, "dev001", relay.Addr(), key)
	body := get(t, url)
	if !strings.Contains(body, "hello from the dev server") {
		t.Fatalf("GET %s = %q", url, body)
	}
}

func TestADevServerOnIPv6LocalhostOnlyIsReachable(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback on this machine: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	port := fakeDevServerOn(t, ln, "hello over IPv6")
	h, err := devserver.StartHolder(ctx, devserver.HolderOptions{
		Relay: relay.Addr(), PIN: "dev006", Key: key, LocalPort: port,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	url := devLocalURL(t, ctx, "dev006", relay.Addr(), key)
	if got := get(t, url); !strings.Contains(got, "hello over IPv6") {
		t.Errorf("on the machine that runs it, GET %s = %q", url, got)
	}
	sessionnet.StopServingLocally("dev006", "dev")
	if got := get(t, url); !strings.Contains(got, "hello over IPv6") {
		t.Errorf("over the session network, GET %s = %q", url, got)
	}
}

func TestDevLocalURLIsANamedStablePort(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	port := fakeDevServer(t, "named")
	h, err := devserver.StartHolder(ctx, devserver.HolderOptions{
		Relay: relay.Addr(), PIN: "dev002", Key: key, LocalPort: port,
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	url := devLocalURL(t, ctx, "dev002", relay.Addr(), key)
	if !strings.HasPrefix(url, "http://dev002.club.localhost:") {
		t.Fatalf("dev URL is %q, want the RFC 6761 *.localhost name", url)
	}
	if again := devLocalURL(t, ctx, "dev002", relay.Addr(), key); again != url {
		t.Fatalf("dev URL moved: %q then %q", url, again)
	}

	_, portStr, _ := net.SplitHostPort(strings.TrimPrefix(url, "http://"))
	if body := get(t, "http://[::1]:"+portStr+"/"); !strings.Contains(body, "named") {
		t.Fatalf("GET over ::1 = %q — the forwarder is v4 only", body)
	}
}

func TestWebsocketUpgradeSurvivesTheSplice(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	port := fakeDevServer(t, "ws")
	h, err := devserver.StartHolder(ctx, devserver.HolderOptions{
		Relay: relay.Addr(), PIN: "dev003", Key: key, LocalPort: port,
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	url := devLocalURL(t, ctx, "dev003", relay.Addr(), key)
	host := strings.TrimPrefix(url, "http://")
	_, portStr, _ := net.SplitHostPort(host)
	c, err := net.Dial("tcp", "127.0.0.1:"+portStr)
	if err != nil {
		t.Fatalf("dial forwarder: %v", err)
	}
	defer c.Close()
	_, _ = fmt.Fprintf(c, "GET /ws HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n", host)
	br := bufio.NewReader(c)
	_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
	status, err := br.ReadString('\n')
	if err != nil || !strings.Contains(status, "101") {
		t.Fatalf("upgrade status = %q (%v)", status, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("upgrade headers: %v", err)
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}
	if _, err := io.WriteString(c, "frame\n"); err != nil {
		t.Fatalf("write frame: %v", err)
	}
	echo, err := br.ReadString('\n')
	if err != nil || echo != "frame\n" {
		t.Fatalf("post-upgrade echo = %q (%v) — the splice is not byte-level", echo, err)
	}
}

func TestDevPublicationFollowsTheServiceNotTheMachine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()

	first := fakeDevServer(t, "first holder")
	h1, err := devserver.StartHolder(ctx, devserver.HolderOptions{
		Relay: relay.Addr(), PIN: "dev004", Key: key, LocalPort: first,
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	url := devLocalURL(t, ctx, "dev004", relay.Addr(), key)
	if body := get(t, url); !strings.Contains(body, "first holder") {
		t.Fatalf("GET %s = %q", url, body)
	}

	_ = h1.Close()
	second := fakeDevServer(t, "second holder")
	h2, err := devserver.StartHolder(ctx, devserver.HolderOptions{
		Relay: relay.Addr(), PIN: "dev004", Key: key, LocalPort: second,
	})
	if err != nil {
		t.Fatalf("start second holder: %v", err)
	}
	defer h2.Close()
	if h2.URL() != h1.URL() {
		t.Fatalf("published address changed on migration: %q → %q", h1.URL(), h2.URL())
	}
	deadline := time.Now().Add(20 * time.Second)
	var body string
	for time.Now().Before(deadline) {
		if body = tryGet(url); strings.Contains(body, "second holder") {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("after the dev lease moved, %s served %q", url, body)
}

func TestNoLocalPortMeansNoPublication(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relay := startRelay(t)
	if _, err := devserver.StartHolder(ctx, devserver.HolderOptions{
		Relay: relay.Addr(), PIN: "dev005", Key: sessionnet.NewKey(),
	}); err == nil {
		t.Fatal("a holder with no local dev port started — it would publish an endpoint that answers nothing")
	}
}

var siteClient = sessionnet.LocalhostAwareClient()

func get(t *testing.T, url string) string {
	t.Helper()
	resp, err := siteClient.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func tryGet(url string) string {
	resp, err := siteClient.Get(url)
	if err != nil {
		return "error: " + err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}
