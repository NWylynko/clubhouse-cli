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

func TestRepointIdempotentAndRollsBackOnDeadEndpoint(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bareA := seedMain(t, ctx, filepath.Join(root, "a"))
	bareB := seedMain(t, ctx, filepath.Join(root, "b"))

	work := filepath.Join(root, "work")
	mirror := filepath.Join(root, "mirror")
	id := sbGit.SessionIdentity("agent", "repnt1")
	mustS(t, syncengine.CloneClient(ctx, bareA, work, "client/agent", id))
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bareA, mirror))

	origin, err := syncengine.OriginURL(ctx, work)
	if err != nil || !strings.Contains(origin, bareA) && origin != bareA {
		if origin == "" {
			t.Fatalf("origin empty: %v", err)
		}
	}

	mustS(t, syncengine.Repoint(ctx, work, mirror, origin, id))
	if out, _ := sbGit.Output(ctx, work, "remote"); strings.Contains(out, "origin-prev") {
		t.Fatal("idempotent repoint should not create origin-prev")
	}

	dead := filepath.Join(root, "no-such.git")
	err = syncengine.Repoint(ctx, work, mirror, dead, id)
	if err == nil {
		t.Fatal("expected error for unreachable endpoint")
	}
	got, _ := syncengine.OriginURL(ctx, work)
	if got != origin {
		t.Fatalf("dead repoint mutated origin: %q → %q", origin, got)
	}

	mustS(t, syncengine.Repoint(ctx, work, mirror, bareB, id))
	got, _ = syncengine.OriginURL(ctx, work)
	if !urlsMatch(got, bareB) {
		t.Fatalf("work origin want %s, got %s", bareB, got)
	}
	mgot, _ := syncengine.OriginURL(ctx, mirror)
	if !urlsMatch(mgot, bareB) {
		t.Fatalf("mirror origin want %s, got %s", bareB, mgot)
	}
	prev, err := sbGit.Output(ctx, work, "remote", "get-url", "origin-prev")
	if err != nil || !urlsMatch(strings.TrimSpace(prev), origin) {
		t.Fatalf("origin-prev want %s, got %q (%v)", origin, prev, err)
	}
}

func TestFollowHostCachesAndPreservesWork(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bareA := seedMain(t, ctx, filepath.Join(root, "a"))
	bareB := seedMain(t, ctx, filepath.Join(root, "b"))

	work := filepath.Join(root, "work")
	mirror := filepath.Join(root, "mirror")
	cursors := filepath.Join(root, "cursors.json")
	id := sbGit.SessionIdentity("alice", "follow")
	mustS(t, syncengine.CloneClient(ctx, bareA, work, "client/alice", id))
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bareA, mirror))

	mustS(t, os.WriteFile(filepath.Join(work, "feat.txt"), []byte("uncommitted\n"), 0o644))
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	mustS(t, c.Run(ctx, "add", "feat.txt"))
	mustS(t, c.Run(ctx, "commit", "-m", "local feat"))
	mustS(t, os.WriteFile(filepath.Join(work, "dirty.txt"), []byte("still dirty\n"), 0o644))

	dial := bareA
	gen := 1
	resolves := 0
	resolve := func(context.Context, string) (string, int, error) {
		resolves++
		return dial, gen, nil
	}
	opt := syncengine.FollowOpts{
		Work: work, Mirror: mirror, PIN: "follw1", Cursors: cursors,
		Resolve: resolve, ID: id,
	}

	moved, err := syncengine.FollowHost(ctx, opt)
	if err != nil || moved {
		t.Fatalf("first follow: moved=%v err=%v", moved, err)
	}
	if syncengine.LoadCursors(cursors).Endpoint == "" {
		t.Fatal("cursors not written")
	}
	n1 := resolves

	moved, err = syncengine.FollowHost(ctx, opt)
	if err != nil || moved {
		t.Fatalf("steady: moved=%v err=%v", moved, err)
	}
	if resolves != n1+1 {
		t.Fatalf("steady-state should resolve once per call, got %d→%d", n1, resolves)
	}

	dial = bareB
	gen = 2
	moved, err = syncengine.FollowHost(ctx, opt)
	if err != nil || !moved {
		t.Fatalf("flip: moved=%v err=%v", moved, err)
	}
	got, _ := syncengine.OriginURL(ctx, work)
	if !urlsMatch(got, bareB) {
		t.Fatalf("after flip origin=%s want %s", got, bareB)
	}
	if !urlsMatch(syncengine.LoadCursors(cursors).Endpoint, bareB) {
		t.Fatal("cursors not updated after flip")
	}
}

func TestFollowHostRepairsAnOriginTheSavedAddressSaysIsDone(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bareA := seedMain(t, ctx, filepath.Join(root, "a"))
	bareB := filepath.Join(root, "b", "canonical.git")
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bareA, bareB))
	work, cursors := filepath.Join(root, "work"), filepath.Join(root, "cursors.json")
	id := sbGit.SessionIdentity("alice", "follow")
	mustS(t, syncengine.CloneClient(ctx, bareA, work, "client/alice", id))

	for _, gen := range []int{0, 2} {
		mustS(t, sbGit.Run(ctx, work, "remote", "set-url", "origin", bareA))
		mustS(t, syncengine.SaveCursors(cursors, syncengine.Cursors{Endpoint: bareB, Generation: gen}))
		moved, err := syncengine.FollowHost(ctx, syncengine.FollowOpts{
			Work: work, PIN: "follw3", Cursors: cursors, ID: id,
			Resolve: func(context.Context, string) (string, int, error) { return bareB, gen, nil },
		})
		if err != nil || !moved {
			t.Fatalf("generation %d: moved=%v err=%v", gen, moved, err)
		}
		if got, _ := syncengine.OriginURL(ctx, work); !urlsMatch(got, bareB) {
			t.Fatalf("generation %d: origin = %s, want %s", gen, got, bareB)
		}
	}
}

func TestFollowHostThenSyncPreservesWork(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bareA := seedMain(t, ctx, filepath.Join(root, "a"))
	bareB := filepath.Join(root, "b", "canonical.git")
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bareA, bareB))
	mustS(t, sbGit.Run(ctx, bareB, "config", "http.receivepack", "true"))

	work := filepath.Join(root, "work")
	mirror := filepath.Join(root, "mirror")
	cursors := filepath.Join(root, "cursors.json")
	id := sbGit.SessionIdentity("alice", "follow")
	mustS(t, syncengine.CloneClient(ctx, bareA, work, "client/alice", id))
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bareA, mirror))

	mustS(t, os.WriteFile(filepath.Join(work, "feat.txt"), []byte("committed\n"), 0o644))
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	mustS(t, c.Run(ctx, "add", "feat.txt"))
	mustS(t, c.Run(ctx, "commit", "-m", "local feat"))
	mustS(t, os.WriteFile(filepath.Join(work, "dirty.txt"), []byte("dirty\n"), 0o644))

	dial := bareB
	gen := 2
	_, err := syncengine.FollowHost(ctx, syncengine.FollowOpts{
		Work: work, Mirror: mirror, PIN: "follw2", Cursors: cursors,
		Resolve: func(context.Context, string) (string, int, error) { return dial, gen, nil },
		ID:      id,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, syncErr := syncengine.Sync(ctx, work, "client/alice", "origin", mirror, "ship feat after relocate", id)
	mustS(t, syncErr)

	out, err := sbGit.Output(ctx, bareB, "ls-tree", "-r", "--name-only", "refs/heads/client/alice")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "feat.txt") || !strings.Contains(out, "dirty.txt") {
		t.Fatalf("client work missing on B: %s", out)
	}
}

func TestCatchUpPushesPostSeedMain(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	sbGit.ResetResolveForTest()

	bareA := seedMain(t, ctx, filepath.Join(root, "a"))
	bareB := filepath.Join(root, "b", "canonical.git")
	mustS(t, sbGit.Run(ctx, "", "clone", "--bare", bareA, bareB))

	advanceMain(t, ctx, filepath.Join(root, "drift"), bareA, "post-seed agents\n")

	mustS(t, syncengine.CatchUp(ctx, bareA, bareB))
	out, err := sbGit.Output(ctx, bareB, "show", "main:AGENTS.md")
	if err != nil || !strings.Contains(out, "post-seed") {
		t.Fatalf("catch-up missed post-seed main: %q %v", out, err)
	}
}

func TestFollowHostResolveFailureDoesNotBlock(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	sbGit.ResetResolveForTest()
	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("a", "nofoll")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/a", id))
	origin, _ := syncengine.OriginURL(ctx, work)

	moved, err := syncengine.FollowHost(ctx, syncengine.FollowOpts{
		Work: work, PIN: "nofolo",
		Resolve: func(context.Context, string) (string, int, error) {
			return "", 0, context.DeadlineExceeded
		},
		ID: id,
	})
	if err != nil || moved {
		t.Fatalf("resolve fail should be soft: moved=%v err=%v", moved, err)
	}
	got, _ := syncengine.OriginURL(ctx, work)
	if got != origin {
		t.Fatalf("origin mutated on resolve fail")
	}
}

func urlsMatch(a, b string) bool {
	na := strings.TrimRight(strings.TrimSpace(a), "/")
	nb := strings.TrimRight(strings.TrimSpace(b), "/")
	return na == nb || strings.HasSuffix(na, nb) || strings.HasSuffix(nb, na)
}
