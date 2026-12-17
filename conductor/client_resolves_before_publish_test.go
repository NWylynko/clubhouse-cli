package conductor_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func TestTwoClientsResolveTheirOwnConflictsAndTheHubNeverThinks(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	pin := "pull01"

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)

	seedID := sbGit.SessionIdentity("host", pin)
	seed := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: seedID.EnvVars()}
	writeCommitPush(t, ctx, sc, seed, "page.tsx", "base\n", "seed", "main")

	merger := &conductor.Merger{
		Host:    box,
		ID:      sbGit.SessionIdentity("conductor", pin),
		Harness: "claude",
		Resolve: func(_ context.Context, _, branch, _ string, _ []string) (map[string]string, error) {
			t.Errorf("merger resolved %s — under pull-first the clients arrive reconciled", branch)
			return nil, nil
		},
	}

	nickID := sbGit.SessionIdentity("nick", pin)
	nick := filepath.Join(t.TempDir(), "nick")
	if err := syncengine.CloneClient(ctx, box.Bare, nick, "client/nick", nickID); err != nil {
		t.Fatal(err)
	}
	aliceID := sbGit.SessionIdentity("alice", pin)
	alice := filepath.Join(t.TempDir(), "alice")
	if err := syncengine.CloneClient(ctx, box.Bare, alice, "client/alice", aliceID); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(nick, "page.tsx"), []byte("nick line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := syncengine.Sync(ctx, nick, "client/nick", "origin", "", "nick's change", nickID); err != nil {
		t.Fatalf("nick's sync: %v", err)
	}
	if err := merger.Tick(ctx); err != nil {
		t.Fatalf("merger tick: %v", err)
	}

	if err := os.WriteFile(filepath.Join(alice, "page.tsx"), []byte("alice line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = firstErr(syncengine.Sync(ctx, alice, "client/alice", "origin", "", "alice's change", aliceID))
	if err == nil {
		t.Fatal("expected alice's sync to hand her the conflict at the pull")
	}
	if !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("alice's sync failed for the wrong reason: %v", err)
	}
	if got := readMain(ctx, t, box, "page.tsx"); got != "nick line\n" {
		t.Fatalf("main moved while alice was resolving: %q", got)
	}

	if err := os.WriteFile(filepath.Join(alice, "page.tsx"), []byte("nick line\nalice line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := syncengine.Sync(ctx, alice, "client/alice", "origin", "", "resolved", aliceID); err != nil {
		t.Fatalf("alice's re-sync: %v", err)
	}
	if err := merger.Tick(ctx); err != nil {
		t.Fatalf("merger tick after resolution: %v", err)
	}

	if merger.HarnessCalls.Load() != 0 {
		t.Fatalf("hub burned %d harness turns on conflicts the clients had already resolved", merger.HarnessCalls.Load())
	}
	if got := readMain(ctx, t, box, "page.tsx"); got != "nick line\nalice line\n" {
		t.Fatalf("main = %q", got)
	}
}

func TestMergerAbsorbsTheResidualConflict(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	pin := "pull02"

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)

	seedID := sbGit.SessionIdentity("host", pin)
	seed := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: seedID.EnvVars()}
	writeCommitPush(t, ctx, sc, seed, "page.tsx", "base\n", "seed", "main")

	nickID := sbGit.SessionIdentity("nick", pin)
	nick := filepath.Join(t.TempDir(), "nick")
	if err := syncengine.CloneClient(ctx, box.Bare, nick, "client/nick", nickID); err != nil {
		t.Fatal(err)
	}

	writeCommitPush(t, ctx, sc, seed, "page.tsx", "other agent line\n", "other agent", "main")
	if err := os.WriteFile(filepath.Join(nick, "page.tsx"), []byte("nick line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := firstErr(syncengine.Sync(ctx, nick, "client/nick", "origin", "", "nick's change", nickID)); err == nil {
		t.Fatal("expected the pull conflict")
	}

	if err := os.WriteFile(filepath.Join(nick, "page.tsx"), []byte("nick line\nother agent line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, ctx, sc, seed, "page.tsx", "a third agent line\n", "third agent", "main")
	if err := syncengine.Push(ctx, nick, "client/nick", "origin", "resolved", nickID); err != nil {
		t.Fatalf("push must not be blocked by a moving main: %v", err)
	}

	merger := &conductor.Merger{
		Host:    box,
		ID:      sbGit.SessionIdentity("conductor", pin),
		Harness: "claude",
		Resolve: func(_ context.Context, _, _, _ string, conflicted []string) (map[string]string, error) {
			out := map[string]string{}
			for _, p := range conflicted {
				out[p] = "hub resolved\n"
			}
			return out, nil
		},
	}
	if err := merger.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if merger.HarnessCalls.Load() == 0 {
		t.Fatal("the merger must still absorb the residual conflict — that is its remaining job")
	}
	if got := readMain(ctx, t, box, "page.tsx"); got != "hub resolved\n" {
		t.Fatalf("main = %q", got)
	}
}

func firstErr(_ syncengine.Base, err error) error { return err }
