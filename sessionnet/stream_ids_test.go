package sessionnet_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestRandomStreamIDs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	relay := startRelay(t)

	open := func(pin, greeting string) interface {
		io.ReadWriteCloser
		SetReadDeadline(time.Time) error
	} {
		c, err := dialRelayRaw(ctx, relay.URL(), pin, "git")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if _, err := fmt.Fprintf(c, "%s %s\n", sessionnet.Proto, greeting); err != nil {
			t.Fatal(err)
		}
		return c
	}

	holder := open("rndid1", "register rndid1 git")
	if got := readLine(t, holder); got != "ok" {
		t.Fatalf("register = %q, want ok", got)
	}

	seen := map[string]bool{}
	for n := 1; n <= 3; n++ {
		client := open("rndid1", "connect rndid1 git")
		id, ok := strings.CutPrefix(readLine(t, holder), "accept ")
		if !ok || len(id) < 16 || strings.Contains(id, "rndid1") || seen[id] {
			t.Errorf("stream id %d = %q", n, id)
		}
		seen[id] = true

		other := open("rndid2", fmt.Sprintf("accept rndid2 git rndid1-%d", n))
		_ = other.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := other.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Errorf("unknown stream id %d: read = %v, want EOF", n, err)
		}

		data := open("rndid1", "accept rndid1 git "+id)
		if got := readLine(t, client); got != "ok" {
			t.Fatalf("connect %d = %q, want ok", n, got)
		}
		if _, err := io.WriteString(data, "hello\n"); err != nil {
			t.Fatal(err)
		}
		if got := readLine(t, client); got != "hello" {
			t.Fatalf("client %d read %q, want hello", n, got)
		}
	}
}
