package gitserver_test

import (
	"context"
	"path/filepath"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestClosingRightAfterPublishingNeverCrashes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	bare := filepath.Join(t.TempDir(), "bare.git")
	if err := sbGit.Run(ctx, "", "init", "-q", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	key := sessionnet.NewKey()
	for i := range 40 {
		s := &gitserver.Server{Bare: bare, Session: &gitserver.SessionNet{
			Relay: relay.Addr(), PIN: "race01", Key: key, Context: ctx,
		}}
		if _, err := s.Start("main.git"); err != nil {
			t.Fatalf("round %d: start: %v", i, err)
		}
		if err := s.Close(ctx); err != nil {
			t.Fatalf("round %d: close: %v", i, err)
		}
	}
}
