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

func TestRelayAttributesSourceThroughAProxyUpgrade(t *testing.T) {
	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	relay.ProxyHops = 2
	relay.RegisterBurst = 2
	relay.RegisterRate = time.Hour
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

	ctx := context.Background()
	register := func(pin, client string) string {
		t.Helper()
		xff = client
		wsURL := "ws" + strings.TrimPrefix(front.URL, "http") + sessionnet.RelayPath + "/" + pin + "/git"
		c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			CompressionMode: websocket.CompressionDisabled,
		})
		if err != nil {
			t.Fatalf("dial via proxy: %v", err)
		}
		conn := websocket.NetConn(ctx, c, websocket.MessageBinary)
		defer conn.Close()
		if _, err := fmt.Fprintf(conn, "clubhouse-relay/1 register %s git\n", pin); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			t.Fatalf("read register reply: %v", err)
		}
		return strings.TrimSpace(line)
	}

	if got := register("hop001", "203.0.113.10"); got != "ok" {
		t.Fatalf("first register from client A: %q", got)
	}
	if got := register("hop002", "203.0.113.10"); got != "ok" {
		t.Fatalf("second register from client A: %q", got)
	}
	if got := register("hop003", "203.0.113.10"); got != "rate-limited" {
		t.Fatalf("third register from client A should exhaust the per-source burst: %q", got)
	}
	if got := register("hop004", "203.0.113.20"); got != "ok" {
		t.Fatalf("client B must not share client A's bucket when hops attributes through the proxy: %q", got)
	}
}
