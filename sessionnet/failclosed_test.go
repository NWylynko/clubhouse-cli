package sessionnet_test

import (
	"context"
	"crypto/rand"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestRelayRefusesToStartWithoutATicketKeyOrAnExplicitOptOut(t *testing.T) {
	r := sessionnet.NewRelay()
	err := r.Start("127.0.0.1:0")
	if err == nil {
		_ = r.Close()
		t.Fatal("a relay with no TicketPublic and no AllowUnauthenticated started — the library is fail-open")
	}
	for _, want := range []string{"TicketPublic", "AllowUnauthenticated"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal should name %s so the caller knows both doors; got %q", want, err)
		}
	}
	if r.Addr() != "" {
		t.Fatalf("a refused relay must not be listening, but Addr() = %q", r.Addr())
	}

	open := sessionnet.NewRelay()
	open.AllowUnauthenticated = true
	if err := open.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("explicit opt-out must still start: %v", err)
	}
	_ = open.Close()
}

func TestDirectListenerDoesNotConfirmWhichSessionItHolds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()
	ln, addr := serveWithDirect(t, ctx, relay.Addr(), "oracl1", key)
	defer ln.Close()

	probe := func(pin string) (answer string, gotBytes int) {
		c, err := dialRelayRaw(ctx, "ws://"+addr, pin, "git")
		if err != nil {
			t.Fatalf("probe %s: %v", pin, err)
		}
		defer c.Close()
		if _, err := io.WriteString(c, sessionnet.Proto+" direct "+pin+" git\n"); err != nil {
			t.Fatalf("probe %s: greeting: %v", pin, err)
		}
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		line := make([]byte, 0, 8)
		for {
			b := make([]byte, 1)
			if _, err := c.Read(b); err != nil {
				return "<closed>", 0
			}
			line = append(line, b[0])
			if b[0] == '\n' {
				break
			}
		}
		answer = strings.TrimSpace(string(line))
		pub := make([]byte, 32)
		if _, err := rand.Read(pub); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Write(pub); err != nil {
			return answer, 0
		}
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 4096)
		for {
			n, err := c.Read(buf)
			gotBytes += n
			if err != nil {
				return answer, gotBytes
			}
		}
	}

	wrongKeyAns, wrongKeyBytes := probe("oracl1")
	wrongPinAns, wrongPinBytes := probe("nopin1")
	if wrongKeyAns != wrongPinAns {
		t.Fatalf("the greeting answer confirms whether this host holds the pin: right pin → %q, wrong pin → %q", wrongKeyAns, wrongPinAns)
	}
	if wrongKeyBytes != wrongPinBytes {
		t.Fatalf("the handshake shape confirms whether this host holds the pin: right pin → %d bytes, wrong pin → %d bytes", wrongKeyBytes, wrongPinBytes)
	}
}
