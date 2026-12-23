package sessionnet_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

const moreThanMayWait = 300

func TestAGreetingHasALengthLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	relay := startRelay(t)
	ln, direct := serveWithDirect(t, ctx, relay.Addr(), "greet1", sessionnet.NewKey())
	defer ln.Close()

	for _, door := range []struct{ name, addr, verb string }{
		{"direct listener", direct, "direct"},
		{"relay", relay.Addr(), "connect"},
	} {
		for _, tc := range []struct {
			padding int
			want    string
		}{{3000, "ok\n"}, {8192, ""}} {
			t.Run(fmt.Sprintf("%s, %d bytes of padding", door.name, tc.padding), func(t *testing.T) {
				c, err := dialRelayRaw(ctx, door.addr, "greet1", "git")
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				if _, err := fmt.Fprintf(c, "clubhouse-relay/1 %s greet1 git%s\n", door.verb, strings.Repeat(" ", tc.padding)); err != nil {
					t.Fatal(err)
				}
				_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
				got := make([]byte, 3)
				n, err := io.ReadFull(c, got)
				if string(got[:n]) != tc.want {
					t.Fatalf("answered %q (%v), want %q", got[:n], err, tc.want)
				}
			})
		}
	}
}

func TestIdleConnectionsNeverKeepAMemberOut(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()
	ln, direct := serveWithDirect(t, ctx, relay.Addr(), "idle01", key)
	defer ln.Close()

	for _, door := range []struct {
		name, addr, path string
		direct           func(string) string
	}{
		{"direct listener", direct, "direct ", func(string) string { return direct }},
		{"relay", relay.Addr(), "relay ", nil},
	} {
		for _, idle := range []struct {
			name string
			open func() (io.ReadCloser, error)
		}{
			{"sends nothing", func() (io.ReadCloser, error) { return net.Dial("tcp", door.addr) }},
			{"never greets", func() (io.ReadCloser, error) { return dialRelayRaw(ctx, door.addr, "idle01", "git") }},
			{"never finishes the handshake", func() (io.ReadCloser, error) {
				c, err := dialRelayRaw(ctx, door.addr, "idle01", "git")
				if err == nil {
					_, err = io.WriteString(c, "clubhouse-relay/1 direct idle01 git\n")
				}
				return c, err
			}},
		} {
			if door.direct == nil && idle.name == "never finishes the handshake" {
				continue
			}
			t.Run(door.name+", "+idle.name, func(t *testing.T) {
				d := &sessionnet.Dialer{Relay: relay.Addr(), PIN: "idle01", Key: key, Direct: door.direct}
				live, err := d.Dial(ctx, "git")
				if err != nil {
					t.Fatalf("open a session first: %v", err)
				}
				defer live.Close()

				var oldest io.ReadCloser
				for i := range moreThanMayWait {
					c, err := idle.open()
					if err != nil {
						t.Fatalf("idle connection %d: %v", i, err)
					}
					defer c.Close()
					if oldest == nil {
						oldest = c
					}
				}

				if err := echo(t, ctx, d, "git", "still welcome"); err != nil {
					t.Fatalf("a member could not connect past %d idle connections: %v", moreThanMayWait, err)
				}
				if got := sessionnet.LastPath("idle01", "git"); !strings.HasPrefix(got, door.path) {
					t.Fatalf("LastPath = %q, want %q", got, door.path)
				}
				if _, err := io.WriteString(live, "hi"); err != nil {
					t.Fatalf("the session opened first was dropped: %v", err)
				}
				got := make([]byte, 2)
				_ = live.SetReadDeadline(time.Now().Add(10 * time.Second))
				if _, err := io.ReadFull(live, got); err != nil || string(got) != "hi" {
					t.Fatalf("the session opened first was dropped: %q %v", got, err)
				}

				closed := make(chan struct{})
				go func() { _, _ = io.Copy(io.Discard, oldest); close(closed) }()
				select {
				case <-closed:
				case <-time.After(5 * time.Second):
					t.Fatalf("the oldest of %d idle connections is still open — nothing limits how many wait", moreThanMayWait)
				}
			})
		}
	}
}
