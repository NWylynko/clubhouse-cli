package sessionnet_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func echo(t *testing.T, ctx context.Context, d *sessionnet.Dialer, service, msg string) error {
	t.Helper()
	c, err := d.Dial(ctx, service)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := io.WriteString(c, msg+"\n"); err != nil {
		return err
	}
	buf := make([]byte, len(msg)+1)
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.ReadFull(c, buf); err != nil {
		return err
	}
	if string(buf) != msg+"\n" {
		t.Fatalf("echo = %q, want %q", string(buf), msg+"\n")
	}
	return nil
}

func TestRelayWorksBehindAnHTTPReverseProxy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)

	origin, err := url.Parse("http://" + relay.Addr())
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(httputil.NewSingleHostReverseProxy(origin))
	defer front.Close()
	frontRelay := "ws://" + strings.TrimPrefix(front.URL, "http://") + "/relay/v1"

	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: frontRelay, PIN: "proxy1", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatalf("serve through the proxy: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{Relay: frontRelay, PIN: "proxy1", Key: key}
	if err := echo(t, ctx, d, "git", "through the tunnel"); err != nil {
		t.Fatalf("clone through an HTTP ingress: %v", err)
	}
}

func TestRelayServesHealthz(t *testing.T) {
	relay := startRelay(t)
	resp, err := http.Get("http://" + relay.Addr() + "/healthz")
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", resp.StatusCode)
	}
}

func TestBareHostPortIsAcceptedAndNormalized(t *testing.T) {
	got, err := sessionnet.NormalizeRelayURL("127.0.0.1:7778")
	if err != nil {
		t.Fatal(err)
	}
	if got != "ws://127.0.0.1:7778/relay/v1" {
		t.Fatalf("normalized = %q", got)
	}
	if got, err = sessionnet.NormalizeRelayURL("wss://relay.example/relay/v1"); err != nil || got != "wss://relay.example/relay/v1" {
		t.Fatalf("wss passthrough = %q, %v", got, err)
	}
}

func captureLogs(t *testing.T) *syncBuf {
	t.Helper()
	buf := &syncBuf{}
	prev := logx.SetOutput(buf)
	t.Cleanup(func() { logx.SetOutput(prev) })
	return buf
}

type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestHolderLinkFlapsMidSpliceAndClientsRecover(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	flap := &flappingDialer{}
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "flap01", Service: "git", Key: key,
		DialContext: flap.dial,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{Relay: relay.Addr(), PIN: "flap01", Key: key}
	if err := echo(t, ctx, d, "git", "before"); err != nil {
		t.Fatalf("before the flap: %v", err)
	}

	flap.sever()

	deadline := time.Now().Add(45 * time.Second)
	for {
		err := echo(t, ctx, d, "git", "after")
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("holder never recovered from a link flap: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func TestBlackholedHolderLinkIsEvictedAndRecovers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	hole := &blackholeDialer{}
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "hole01", Service: "git", Key: key,
		DialContext: hole.dial,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{Relay: relay.Addr(), PIN: "hole01", Key: key}
	if err := echo(t, ctx, d, "git", "before"); err != nil {
		t.Fatalf("before the blackhole: %v", err)
	}

	hole.blackhole()

	deadline := time.Now().Add(75 * time.Second)
	for {
		if err := echo(t, ctx, d, "git", "after"); err == nil {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("a black-holed holder never recovered — clients stayed spliced onto a corpse: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

type blackholeDialer struct {
	mu    sync.Mutex
	conns []*deadConn
}

func (b *blackholeDialer) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	dc := &deadConn{Conn: c, closed: make(chan struct{})}
	b.mu.Lock()
	b.conns = append(b.conns, dc)
	b.mu.Unlock()
	return dc, nil
}

func (b *blackholeDialer) blackhole() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.conns {
		c.silence()
	}
}

type deadConn struct {
	net.Conn
	mu     sync.Mutex
	dead   bool
	closed chan struct{}
	once   sync.Once
}

func (c *deadConn) silence() {
	c.mu.Lock()
	c.dead = true
	c.mu.Unlock()
}

func (c *deadConn) isDead() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dead
}

func (c *deadConn) Write(p []byte) (int, error) {
	if c.isDead() {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

func (c *deadConn) Read(p []byte) (int, error) {
	if !c.isDead() {
		n, err := c.Conn.Read(p)
		if !c.isDead() {
			return n, err
		}
	}
	<-c.closed
	return 0, net.ErrClosed
}

func (c *deadConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

type flappingDialer struct {
	mu    sync.Mutex
	conns []net.Conn
}

func (f *flappingDialer) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.conns = append(f.conns, c)
	f.mu.Unlock()
	return c, nil
}

func (f *flappingDialer) sever() {
	f.mu.Lock()
	conns := f.conns
	f.conns = nil
	f.mu.Unlock()
	for _, c := range conns {
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetLinger(0)
		}
		_ = c.Close()
	}
}

func TestRegistrationFloodIsThrottledButAReconnectingHolderIsNot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	relay.RegisterBurst = 5
	relay.RegisterRate = time.Hour
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	key := sessionnet.NewKey()

	flap := &flappingDialer{}
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "flood1", Service: "git", Key: key,
		DialContext: flap.dial,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	var refused int
	for i := 0; i < 40; i++ {
		l, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
			Relay: relay.Addr(), PIN: "squat1", Service: "git", Key: sessionnet.NewKey(),
		})
		if err != nil {
			refused++
		} else {
			defer l.Close()
		}
	}
	if refused == 0 {
		t.Fatal("a registration flood was never throttled")
	}

	flap.sever()
	deadline := time.Now().Add(45 * time.Second)
	for {
		err := echo(t, ctx, &sessionnet.Dialer{Relay: relay.Addr(), PIN: "flood1", Key: key}, "git", "recovered")
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the throttle blocked a legitimate holder reconnecting: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
