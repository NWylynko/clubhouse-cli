package joindaemon

import (
	"context"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestAMergeDueDuringAPauseWaitsForItToEnd(t *testing.T) {
	gittest.RequireBin(t)
	relay := handoverRelay(t)
	cp, url := newLeaseControl(t, relay.Addr(), sessionnet.NewKey())
	ctx := context.Background()
	a := handoverMember(t, url, "a")
	cp.handTo(controlplane.ServiceGit, "a")
	if err := a.Placement.Tick(ctx); err != nil || !a.ServesGit() {
		t.Fatalf("setup: a taking git: %v", err)
	}
	rev := func(ref string) string {
		out, err := sbGit.Output(ctx, a.Paths.Main, "rev-parse", ref)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	work := t.TempDir()
	c := &sbGit.Cmd{Dir: work, Env: sbGit.SessionIdentity("ada", handPIN).EnvVars()}
	for _, args := range [][]string{
		{"clone", "-q", a.served.Srv.URL(), "."},
		{"commit", "-q", "--allow-empty", "-m", "ada's work"},
		{"push", "-q", "origin", "HEAD:refs/heads/client/ada"},
	} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}

	token, err := gitserver.PauseWrites(ctx, a.served.Srv.URL())
	if err != nil {
		t.Fatal(err)
	}
	before := rev("main")
	a.tickMechanicalMerger(ctx)
	if got := rev("main"); got != before {
		t.Fatalf("the laptop's own merger moved main during the pause: %s → %s", before, got)
	}
	if err := gitserver.ResumeWrites(ctx, a.served.Srv.URL(), token); err != nil {
		t.Fatal(err)
	}
	a.tickMechanicalMerger(ctx)
	if err := sbGit.Run(ctx, a.Paths.Main, "merge-base", "--is-ancestor", "client/ada", "main"); err != nil {
		t.Fatalf("the merge that was due never landed after the pause: %v", err)
	}
}
