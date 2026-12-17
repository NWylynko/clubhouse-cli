package syncengine_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func seedMain(t *testing.T, ctx context.Context, root string) string {
	t.Helper()
	bare := filepath.Join(root, "canonical.git")
	mustS(t, sbGit.Run(ctx, "", "init", "--bare", bare))
	seed := filepath.Join(root, "seed")
	mustS(t, sbGit.Run(ctx, "", "clone", bare, seed))
	id := sbGit.SessionIdentity("host", "pull01")
	c := &sbGit.Cmd{Dir: seed, Env: id.EnvVars()}
	mustS(t, os.WriteFile(filepath.Join(seed, "README.md"), []byte("# proj\n"), 0o644))
	mustS(t, c.Run(ctx, "add", "-A"))
	mustS(t, c.Run(ctx, "commit", "-m", "seed"))
	mustS(t, c.Run(ctx, "branch", "-M", "main"))
	mustS(t, c.Run(ctx, "push", "origin", "main"))
	return bare
}

func advanceMain(t *testing.T, ctx context.Context, root, bare, content string) {
	t.Helper()
	tmp := filepath.Join(root, "advance")
	mustS(t, sbGit.Run(ctx, "", "clone", "--branch", "main", bare, tmp))
	id := sbGit.SessionIdentity("other", "pull01")
	c := &sbGit.Cmd{Dir: tmp, Env: id.EnvVars()}
	mustS(t, os.WriteFile(filepath.Join(tmp, "AGENTS.md"), []byte(content), 0o644))
	mustS(t, c.Run(ctx, "add", "-A"))
	mustS(t, c.Run(ctx, "commit", "-m", "add agents from teammate"))
	mustS(t, c.Run(ctx, "push", "origin", "main"))
}

func TestPullDoesNotAbortOnUntrackedCollision(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)

	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))
	mustS(t, os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("client-side contract\n"), 0o644))

	advanceMain(t, ctx, root, bare, "teammate's agents doc\n")

	_, err := syncengine.Pull(ctx, work, "origin", "", "", id)

	if err != nil && strings.Contains(err.Error(), "would be overwritten") {
		t.Fatalf("pull aborted instead of leaving a resolvable conflict: %v", err)
	}
	agents, readErr := os.ReadFile(filepath.Join(work, "AGENTS.md"))
	if readErr != nil {
		t.Fatalf("AGENTS.md missing after pull: %v", readErr)
	}
	if !strings.Contains(string(agents), "<<<<<<<") {
		t.Fatalf("expected conflict markers for the agent to resolve, got:\n%s", agents)
	}
}

func TestPullMergesIdenticalUntracked(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))
	mustS(t, os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("same bytes\n"), 0o644))
	advanceMain(t, ctx, root, bare, "same bytes\n")

	if _, err := syncengine.Pull(ctx, work, "origin", "", "", id); err != nil {
		t.Fatalf("identical untracked file should merge cleanly, got: %v", err)
	}
}

func TestPushRefusesUnresolvedConflictMarkers(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))

	mustS(t, os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("client side\n"), 0o644))
	mustS(t, syncengine.Push(ctx, work, "client/agent", "origin", "client edit", id))
	advanceMain(t, ctx, root, bare, "teammate side\n")

	if _, err := syncengine.Pull(ctx, work, "origin", "", "", id); err == nil {
		t.Fatal("expected a pull conflict to set up the scenario")
	}
	body, _ := os.ReadFile(filepath.Join(work, "AGENTS.md"))
	if !strings.Contains(string(body), "<<<<<<<") {
		t.Fatalf("precondition: expected conflict markers after pull, got:\n%s", body)
	}

	err := syncengine.Push(ctx, work, "client/agent", "origin", "second try", id)
	if err == nil {
		t.Fatal("push should refuse to commit a tree with unresolved conflict markers")
	}
	if !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("expected a conflict-related error, got: %v", err)
	}

	check := filepath.Join(root, "check")
	mustS(t, sbGit.Run(ctx, "", "clone", "--branch", "client/agent", bare, check))
	pushed, _ := os.ReadFile(filepath.Join(check, "AGENTS.md"))
	if strings.Contains(string(pushed), "<<<<<<<") {
		t.Fatalf("conflict markers were pushed to the branch:\n%s", pushed)
	}
}

func TestPushProceedsAfterConflictResolved(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))
	mustS(t, os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("client side\n"), 0o644))
	mustS(t, syncengine.Push(ctx, work, "client/agent", "origin", "client edit", id))
	advanceMain(t, ctx, root, bare, "teammate side\n")
	_, _ = syncengine.Pull(ctx, work, "origin", "", "", id)

	mustS(t, os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("merged both sides\n"), 0o644))
	if err := syncengine.Push(ctx, work, "client/agent", "origin", "resolved", id); err != nil {
		t.Fatalf("push after a clean resolution should succeed, got: %v", err)
	}
	check := filepath.Join(root, "check")
	mustS(t, sbGit.Run(ctx, "", "clone", "--branch", "client/agent", bare, check))
	got, _ := os.ReadFile(filepath.Join(check, "AGENTS.md"))
	if string(got) != "merged both sides\n" {
		t.Fatalf("resolved content not pushed, got: %q", got)
	}
}

func mustS(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
