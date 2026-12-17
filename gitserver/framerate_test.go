package gitserver_test

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestARealCloneCoalescesIntoLargeFrames(t *testing.T) {
	gittest.RequireBin(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	key := sessionnet.NewKey()
	pin := "frame1"

	dir := t.TempDir()
	bare := filepath.Join(dir, "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	payloadBytes := seedStreamingRepo(t, ctx, dir, bare, pin)

	s := &gitserver.Server{Bare: bare, Session: &gitserver.SessionNet{
		Relay: relay.Addr(), PIN: pin, Key: key, Context: ctx,
	}}
	if _, err := s.Start("canonical.git"); err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	local, err := sessionnet.LocalURL(ctx, s.SessionURL(), relay.Addr(), key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	before := sessionnet.RecordsWritten()
	start := time.Now()
	clone := filepath.Join(dir, "clone")
	if err := sbGit.Run(ctx, "", "clone", local, clone); err != nil {
		t.Fatalf("clone: %v", err)
	}
	elapsed := time.Since(start)
	frames := sessionnet.RecordsWritten() - before

	if frames == 0 {
		t.Fatal("the clone sent no session-network frames — the counter is not wired, so this test proves nothing")
	}
	avg := float64(payloadBytes) / float64(frames)
	t.Logf("cloned %d bytes of payload in %d frames (%.0f bytes/frame) over %s → %.0f frames/s locally",
		payloadBytes, frames, avg, elapsed.Round(time.Millisecond),
		float64(frames)/elapsed.Seconds())

	const wantAvgBytes = 12 * 1024
	if avg < wantAvgBytes {
		t.Fatalf("average frame is %.0f bytes, want at least %d — at the relay's 8 MiB/s pace that is "+
			"%.0f frames/s against a ~1000/s soft limit",
			avg, wantAvgBytes, (8<<20)/avg)
	}
}

func seedStreamingRepo(t *testing.T, ctx context.Context, dir, bare, pin string) int64 {
	t.Helper()
	seed := filepath.Join(dir, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sbGit.Run(ctx, "", "init", "-b", "main", seed); err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(1))
	var total int64
	for i := 0; i < 24; i++ {
		blob := make([]byte, 192<<10)
		if _, err := rng.Read(blob); err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(seed, fmt.Sprintf("blob-%02d.bin", i))
		if err := os.WriteFile(name, blob, 0o644); err != nil {
			t.Fatal(err)
		}
		total += int64(len(blob))
	}
	c := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "seed"}, {"push", bare, "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	return total
}

func TestCoalescingCostsNoLatencyOnSmallTraffic(t *testing.T) {
	gittest.RequireBin(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	key := sessionnet.NewKey()
	pin := "frame2"

	dir := t.TempDir()
	bare := filepath.Join(dir, "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sbGit.Run(ctx, "", "init", "-b", "main", seed); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("small\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "seed"}, {"push", bare, "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}

	s := &gitserver.Server{Bare: bare, Session: &gitserver.SessionNet{
		Relay: relay.Addr(), PIN: pin, Key: key, Context: ctx,
	}}
	if _, err := s.Start("canonical.git"); err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	local, err := sessionnet.LocalURL(ctx, s.SessionURL(), relay.Addr(), key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := sbGit.Run(ctx, "", "clone", local, filepath.Join(dir, "clone")); err != nil {
		t.Fatalf("small clone: %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("a one-file clone took %s — the coalescing buffer is waiting on something", took)
	}
}
