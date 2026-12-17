package sessionnet_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func echoServer(t *testing.T, ln net.Listener) {
	t.Helper()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
}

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

func TestClientReachesHolderThroughTheRelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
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
	if _, err := io.WriteString(c, "hello session\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 64)
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	n, err := c.Read(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got := string(buf[:n]); got != "hello session\n" {
		t.Fatalf("echo = %q, want %q", got, "hello session\n")
	}
}

func TestWrongSessionKeyIsRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	relay := startRelay(t)

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "abc123", Service: "git", Key: sessionnet.NewKey(),
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{Relay: relay.Addr(), PIN: "abc123", Key: sessionnet.NewKey()}
	c, err := d.Dial(ctx, "git")
	if err == nil {
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _ = io.WriteString(c, "hello\n")
		if _, rerr := c.Read(make([]byte, 16)); rerr == nil {
			t.Fatal("a client with the wrong session key exchanged traffic with the holder")
		}
		c.Close()
		return
	}
	if !strings.Contains(err.Error(), "handshake") {
		t.Fatalf("want a handshake failure, got %v", err)
	}
}

func TestRelaySeesOnlyCiphertext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	relay := startRelay(t)
	var seen []byte
	relay.OnBytes = func(b []byte) { seen = append(seen, b...) }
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
	secret := "PRIVATE-SOURCE-CODE-MARKER"
	if _, err := io.WriteString(c, secret+"\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 128)
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Read(buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(seen), secret) {
		t.Fatalf("the relay saw plaintext %q in %q", secret, string(seen))
	}
}

func TestForwarderGivesGitAStableLoopbackURL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "abc123", Service: "dev", Key: key,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "served %s", r.URL.Path)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	fwd, err := sessionnet.Forward(ctx, sessionnet.ForwarderConfig{
		Relay: relay.Addr(), PIN: "abc123", Service: "dev", Key: key,
	})
	if err != nil {
		t.Fatalf("forward: %v", err)
	}
	defer fwd.Close()

	resp, err := http.Get(fwd.URL() + "/canonical.git")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "served /canonical.git" {
		t.Fatalf("body = %q", string(body))
	}
}

func TestHolderReconnectsAfterTheRelayRestarts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	relay := startRelay(t)
	addr := relay.Addr()
	key := sessionnet.NewKey()

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: addr, PIN: "abc123", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{Relay: addr, PIN: "abc123", Key: key}
	c, err := d.Dial(ctx, "git")
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	c.Close()

	_ = relay.Close()
	relay2 := sessionnet.NewRelay()
	relay2.AllowUnauthenticated = true
	if err := relay2.Start(addr); err != nil {
		t.Fatalf("restart relay on %s: %v", addr, err)
	}
	defer relay2.Close()

	deadline := time.Now().Add(30 * time.Second)
	for {
		c, err := d.Dial(ctx, "git")
		if err == nil {
			_, _ = io.WriteString(c, "after\n")
			buf := make([]byte, 16)
			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			n, rerr := c.Read(buf)
			c.Close()
			if rerr == nil && string(buf[:n]) == "after\n" {
				return
			}
			err = rerr
		}
		if time.Now().After(deadline) {
			t.Fatalf("holder never re-registered after the relay restarted: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
