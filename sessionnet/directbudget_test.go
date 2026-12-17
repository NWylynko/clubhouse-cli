package sessionnet_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestADeadDirectAddressDoesNotStallTheRelayFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	relay := startRelay(t)
	key := sessionnet.NewKey()

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "deadir", Service: "git", Key: key,
	})
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	blackhole, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blackhole.Close()
	go func() {
		for {
			c, err := blackhole.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()

	d := &sessionnet.Dialer{
		Relay: relay.Addr(), PIN: "deadir", Key: key,
		Direct: func(string) string { return blackhole.Addr().String() },
	}
	start := time.Now()
	c, err := d.Dial(ctx, "git")
	took := time.Since(start)
	if err != nil {
		t.Fatalf("dial fell through to nothing: %v", err)
	}
	defer c.Close()
	if got := sessionnet.LastPath("deadir", "git"); got == "" || got[:5] != "relay" {
		t.Fatalf("connected via %q, want the relay", got)
	}
	if took > 15*time.Second {
		t.Fatalf("the relay fallback took %s — a dead direct address must cost a bounded probe, not the whole connect budget", took)
	}
}
