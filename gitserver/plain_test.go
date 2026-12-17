package gitserver_test

import (
	"context"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/netbind"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestPlainListenerBindsLoopbackEvenWhenBindIsRoutable(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()

	dir := t.TempDir()
	bare := filepath.Join(dir, "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	s := &gitserver.Server{Bare: bare, Bind: "auto"}
	plainURL, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	u, err := url.Parse(plainURL)
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	if host != "127.0.0.1" {
		t.Fatalf("plain listener advertised %s — want 127.0.0.1 (Bind=auto must not open the unauthenticated door on a routable address)", host)
	}

	routable, err := netbind.RoutableIP()
	if err != nil {
		t.Logf("no routable IP to probe from outside loopback: %v", err)
		return
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(routable, port), 500*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatalf("plain listener answered on routable %s:%s — unauthenticated push is open on the LAN", routable, port)
	}
}

func TestPlainListenerDoesNotReadAPinnedGitPortEnv(t *testing.T) {
	gittest.RequireBin(t)
	t.Setenv("CLUB_"+"GIT_PORT", "1")

	dir := t.TempDir()
	bare := filepath.Join(dir, "bare.git")
	if err := sbGit.Run(context.Background(), "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	s := &gitserver.Server{Bare: bare}
	plainURL, err := s.Start("canonical.git")
	if err != nil {
		t.Fatalf("Start must use an ephemeral port (ignoring "+"CLUB_"+"GIT_PORT"+"=1): %v", err)
	}
	defer s.Close(context.Background())

	u, err := url.Parse(plainURL)
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	if port == "1" {
		t.Fatal("plain listener bound port 1 — " + "CLUB_" + "GIT_PORT" + " is still being read")
	}
}

func TestDirectListenerStillHonoursBind(t *testing.T) {
	gittest.RequireBin(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	routable, err := netbind.RoutableIP()
	if err != nil {
		t.Skipf("no routable IP: %v", err)
	}

	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	dir := t.TempDir()
	bare := seedBare(t, ctx, dir, "dirct1")
	s := &gitserver.Server{
		Bare: bare, Bind: "auto",
		Session: &gitserver.SessionNet{
			Relay: relay.Addr(), PIN: "dirct1", Key: sessionnet.NewKey(),
			Context: ctx, Direct: true,
		},
	}
	plainURL, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	if u, err := url.Parse(plainURL); err != nil {
		t.Fatal(err)
	} else if host, _, _ := net.SplitHostPort(u.Host); host != "127.0.0.1" {
		t.Fatalf("plain listener = %s, want loopback even with Direct", host)
	}

	direct := s.SessionDirect()
	if direct == "" {
		t.Fatal("Bind=auto + Direct published no direct address")
	}
	dhost, _, err := net.SplitHostPort(direct)
	if err != nil {
		t.Fatal(err)
	}
	if dhost != routable {
		t.Fatalf("direct listener = %q, want Bind=auto's routable %s", direct, routable)
	}
	if strings.HasPrefix(dhost, "127.") {
		t.Fatalf("loopback direct address was published: %s", direct)
	}
}
