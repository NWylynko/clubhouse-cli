package syncengine_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func TestSyncPullsBeforeItPushes(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))

	advanceMain(t, ctx, root, bare, "teammate side\n")
	mustS(t, os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("client side\n"), 0o644))

	_, err := syncengine.Sync(ctx, work, "client/agent", "origin", "", "client edit", id)
	if err == nil {
		t.Fatal("expected sync to surface the conflict at the pull")
	}
	if !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("sync failed for the wrong reason: %v", err)
	}

	if published := branchHas(t, ctx, root, bare, "client/agent", "AGENTS.md"); published {
		t.Fatal("sync published an unreconciled branch before resolving it")
	}

	mustS(t, os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("both sides\n"), 0o644))
	if _, err := syncengine.Sync(ctx, work, "client/agent", "origin", "", "resolved", id); err != nil {
		t.Fatalf("re-sync after resolution: %v", err)
	}
	check := filepath.Join(root, "check-resolved")
	mustS(t, sbGit.Run(ctx, "", "clone", "--branch", "client/agent", bare, check))
	got, _ := os.ReadFile(filepath.Join(check, "AGENTS.md"))
	if string(got) != "both sides\n" {
		t.Fatalf("resolution did not reach the branch: %q", got)
	}
	if err := sbGit.Run(ctx, check, "merge-base", "--is-ancestor", "origin/main", "HEAD"); err != nil {
		t.Fatalf("pushed branch does not contain main: %v", err)
	}
}

func TestSyncKeepsTheIntentTrailerOnTheWorkCommit(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))
	mustS(t, os.WriteFile(filepath.Join(work, "feature.txt"), []byte("hi\n"), 0o644))

	if _, err := syncengine.Sync(ctx, work, "client/agent", "origin", "", "add the feature toggle", id); err != nil {
		t.Fatalf("sync: %v", err)
	}
	log, err := sbGit.Output(ctx, work, "log", "-1", "--format=%B")
	if err != nil {
		t.Fatal(err)
	}
	if syncengine.ReadIntent(log) != "add the feature toggle" {
		t.Fatalf("intent trailer lost, commit message was:\n%s", log)
	}
}

func TestSyncOfflineIntegratesLocallyThenFailsAtPush(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))
	mirror := filepath.Join(root, "mirror")
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bare, mirror))

	advanceMain(t, ctx, root, bare, "teammate side\n")
	mustS(t, sbGit.Run(ctx, mirror, "fetch", "origin", "+refs/heads/main:refs/heads/main"))

	mustS(t, os.RemoveAll(bare))
	mustS(t, os.WriteFile(filepath.Join(work, "feature.txt"), []byte("offline work\n"), 0o644))

	_, err := syncengine.Sync(ctx, work, "client/agent", "origin", mirror, "offline chunk", id)
	if err == nil {
		t.Fatal("expected the push half to fail with the hub gone")
	}
	if !strings.Contains(err.Error(), "hub") {
		t.Fatalf("offline failure must name the hub, got: %v", err)
	}

	status, _ := sbGit.Output(ctx, work, "status", "--porcelain")
	if strings.TrimSpace(status) != "" {
		t.Fatalf("offline work left uncommitted: %s", status)
	}
	got, readErr := os.ReadFile(filepath.Join(work, "AGENTS.md"))
	if readErr != nil || string(got) != "teammate side\n" {
		t.Fatalf("mirror's main was not integrated locally (%v): %q", readErr, got)
	}
}

func TestSyncWorksWithControlPlaneStopped(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("CLUB_HOME", home)
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "cpdead")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))
	mirror := filepath.Join(root, "mirror")
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bare, mirror))
	mustS(t, os.WriteFile(filepath.Join(work, "feature.txt"), []byte("still syncing\n"), 0o644))

	mustS(t, session.WriteMembership("cpdead", "m_ondisk", "member-secret-on-disk"))
	dead := controlplane.NewClient("http://127.0.0.1:1")

	_, err := syncengine.Sync(ctx, work, "client/agent", "origin", mirror, "cp down", id)
	if err != nil {
		t.Fatalf("sync must work with the control plane stopped: %v", err)
	}
	syncengine.AnnouncePushed(ctx, dead, "cpdead", "agent", "client/agent", work, "cp down")
}

func TestPullWithoutMirrorAndUnreachableHubPointsAtJoin(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))
	mustS(t, os.RemoveAll(bare))

	_, err := syncengine.Pull(ctx, work, "origin", "", "", id)
	if err == nil {
		t.Fatal("expected the pull to fail with no mirror and no hub")
	}
	if !strings.Contains(err.Error(), "join") {
		t.Fatalf("mirror-less offline pull must point at `join`, got: %v", err)
	}
}

func TestStaleBaseIsReportedAndReachesTheIntentNote(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))
	mirror := filepath.Join(root, "mirror")
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bare, mirror))
	advanceMain(t, ctx, root, bare, "teammate side\n")

	mustS(t, os.WriteFile(filepath.Join(work, "feature.txt"), []byte("work\n"), 0o644))
	base, err := syncengine.Sync(ctx, work, "client/agent", "origin", mirror, "add feature", id)
	if err != nil {
		t.Fatalf("a stale base must never block a sync: %v", err)
	}
	if !base.Stale() {
		t.Fatalf("base should be reported stale: %+v", base)
	}
	if !strings.Contains(base.Report(), "old") && !strings.Contains(base.Report(), "behind") {
		t.Fatalf("stale report should say the base is behind: %q", base.Report())
	}
	log, err := sbGit.Output(ctx, work, "log", "-1", "--format=%B")
	if err != nil {
		t.Fatal(err)
	}
	intent := syncengine.ReadIntent(log)
	if !strings.Contains(intent, "add feature") || !strings.Contains(intent, "base") {
		t.Fatalf("staleness did not reach the intent note: %q", intent)
	}
}

func TestFreshBaseIsNotReportedStale(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))
	mirror := filepath.Join(root, "mirror")
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bare, mirror))

	mustS(t, os.WriteFile(filepath.Join(work, "feature.txt"), []byte("work\n"), 0o644))
	base, err := syncengine.Sync(ctx, work, "client/agent", "origin", mirror, "add feature", id)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if base.Stale() {
		t.Fatalf("a mirror level with the hub is not stale: %+v", base)
	}
	log, _ := sbGit.Output(ctx, work, "log", "-1", "--format=%B")
	if got := syncengine.ReadIntent(log); got != "add feature" {
		t.Fatalf("fresh sync should leave the intent alone, got %q", got)
	}
}

func branchHas(t *testing.T, ctx context.Context, root, bare, branch, path string) bool {
	t.Helper()
	out, err := sbGit.Output(ctx, bare, "ls-tree", "--name-only", branch, path)
	if err != nil {
		t.Fatalf("ls-tree %s: %v", branch, err)
	}
	return strings.TrimSpace(out) != ""
}
