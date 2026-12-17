package gitserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestUnpublishSessionTearsTheRelayRegistrationDown(t *testing.T) {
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

	bare := seedBare(t, ctx, t.TempDir(), "unpub1")
	s := &gitserver.Server{Bare: bare, Session: &gitserver.SessionNet{
		Relay: relay.Addr(), PIN: "unpub1", Key: key, Context: ctx,
	}}
	if _, err := s.Start("canonical.git"); err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	if s.SessionURL() == "" {
		t.Fatal("expected a session URL while published")
	}

	s.UnpublishSession()
	if s.SessionURL() != "" {
		t.Fatalf("SessionURL after unpublish = %q, want empty", s.SessionURL())
	}

	deadline := time.Now().Add(5 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		next, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
			Relay: relay.Addr(), PIN: "unpub1", Service: "git", Key: sessionnet.NewKey(),
		})
		if err == nil {
			_ = next.Close()
			return
		}
		last = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("after UnpublishSession a new holder must register, last err: %v", last)
}
