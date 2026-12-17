package gitserver_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestGitClonesOverTheSessionNetwork(t *testing.T) {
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
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", "netw01").EnvVars()}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "seed"}, {"push", bare, "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}

	s := &gitserver.Server{Bare: bare, Session: &gitserver.SessionNet{
		Relay: relay.Addr(), PIN: "netw01", Key: key, Context: ctx,
	}}
	if _, err := s.Start("canonical.git"); err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	if s.SessionURL() != "club://netw01/git/canonical.git" {
		t.Fatalf("published %q, want a club:// session address", s.SessionURL())
	}

	local, err := sessionnet.LocalURL(ctx, s.SessionURL(), relay.Addr(), key, nil, nil)
	if err != nil {
		t.Fatalf("resolve session URL: %v", err)
	}
	clone := filepath.Join(dir, "clone")
	if err := sbGit.Run(ctx, "", "clone", local, clone); err != nil {
		t.Fatalf("clone over the session network: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(clone, "README.md")); err != nil || string(b) != "hi\n" {
		t.Fatalf("cloned content = %q (%v)", b, err)
	}
}

func TestSessionGitRefusesTheWrongKey(t *testing.T) {
	gittest.RequireBin(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	dir := t.TempDir()
	bare := filepath.Join(dir, "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	s := &gitserver.Server{Bare: bare, Session: &gitserver.SessionNet{
		Relay: relay.Addr(), PIN: "netw02", Key: sessionnet.NewKey(), Context: ctx,
	}}
	if _, err := s.Start("canonical.git"); err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	local, err := sessionnet.LocalURL(ctx, s.SessionURL(), relay.Addr(), sessionnet.NewKey(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := sbGit.Run(ctx, "", "clone", local, filepath.Join(dir, "nope")); err == nil {
		t.Fatal("a client without the session key cloned canonical")
	}
}

func TestGitClonesDirectlyWithoutTouchingTheRelay(t *testing.T) {
	gittest.RequireBin(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	var mu sync.Mutex
	var relayed int
	relay.OnBytes = func(b []byte) { mu.Lock(); relayed += len(b); mu.Unlock() }
	key := sessionnet.NewKey()

	dir := t.TempDir()
	bare := seedBare(t, ctx, dir, "netw03")

	s := &gitserver.Server{Bare: bare, Session: &gitserver.SessionNet{
		Relay: relay.Addr(), PIN: "netw03", Key: key, Context: ctx, Direct: true,
	}}
	if _, err := s.Start("canonical.git"); err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	direct := s.SessionDirect()
	if direct == "" {
		t.Fatal("a session server asked for a direct listener published no address")
	}
	if s.SessionURL() != "club://netw03/git/canonical.git" {
		t.Fatalf("published %q", s.SessionURL())
	}

	local, err := sessionnet.LocalURL(ctx, s.SessionURL(), relay.Addr(), key,
		func(string) string { return direct }, nil)
	if err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(dir, "clone")
	if err := sbGit.Run(ctx, "", "clone", local, clone); err != nil {
		t.Fatalf("direct clone: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(clone, "README.md")); err != nil || string(b) != "hi\n" {
		t.Fatalf("cloned content = %q (%v)", b, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if relayed != 0 {
		t.Fatalf("the relay carried %d bytes for a directly reachable holder", relayed)
	}
}

func TestUnreachableDirectAddressStillClonesViaTheRelay(t *testing.T) {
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

	dir := t.TempDir()
	bare := seedBare(t, ctx, dir, "netw04")
	s := &gitserver.Server{Bare: bare, Session: &gitserver.SessionNet{
		Relay: relay.Addr(), PIN: "netw04", Key: key, Context: ctx,
	}}
	if _, err := s.Start("canonical.git"); err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := dead.Addr().String()
	_ = dead.Close()

	local, err := sessionnet.LocalURL(ctx, s.SessionURL(), relay.Addr(), key,
		func(string) string { return deadAddr }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := sbGit.Run(ctx, "", "clone", local, filepath.Join(dir, "clone")); err != nil {
		t.Fatalf("clone should have fallen back to the relay: %v", err)
	}
}

func seedBare(t *testing.T, ctx context.Context, dir, pin string) string {
	t.Helper()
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
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "seed"}, {"push", bare, "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	return bare
}
