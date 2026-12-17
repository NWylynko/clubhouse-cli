package syncengine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func setupBehindRepos(t *testing.T, ctx context.Context, root string) (bare, work string) {
	t.Helper()
	gittest.RequireBin(t)
	bare = seedMain(t, ctx, root)
	work = filepath.Join(root, "work")
	id := sbGit.SessionIdentity("nick", "beh01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/nick", id))
	return bare, work
}

func TestCommitsBehindMainReadsZeroWhenLevel(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	bare, work := setupBehindRepos(t, ctx, root)
	n, err := syncengine.CommitsBehindMain(ctx, work, bare)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("behind = %d, want 0", n)
	}
}

func advanceMainOnce(t *testing.T, ctx context.Context, root, bare, content, tag string) {
	t.Helper()
	tmp := filepath.Join(root, "advance-"+tag)
	mustS(t, sbGit.Run(ctx, "", "clone", "--branch", "main", bare, tmp))
	id := sbGit.SessionIdentity("other", "pull01")
	c := &sbGit.Cmd{Dir: tmp, Env: id.EnvVars()}
	mustS(t, os.WriteFile(filepath.Join(tmp, "AGENTS.md"), []byte(content), 0o644))
	mustS(t, c.Run(ctx, "add", "-A"))
	mustS(t, c.Run(ctx, "commit", "-m", "advance "+tag))
	mustS(t, c.Run(ctx, "push", "origin", "main"))
}

func TestCommitsBehindMainCountsTeammateCommits(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	bare, work := setupBehindRepos(t, ctx, root)
	advanceMainOnce(t, ctx, root, bare, "teammate one\n", "one")
	advanceMainOnce(t, ctx, root, bare, "teammate two\n", "two")
	advanceMainOnce(t, ctx, root, bare, "teammate three\n", "three")
	n, err := syncengine.CommitsBehindMain(ctx, work, bare)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("behind = %d, want 3", n)
	}
}

func TestASyncedTreeIsLevelWithMain(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	bare, work := setupBehindRepos(t, ctx, root)
	advanceMainOnce(t, ctx, root, bare, "one\n", "a")
	advanceMainOnce(t, ctx, root, bare, "two\n", "b")
	advanceMainOnce(t, ctx, root, bare, "three\n", "c")
	id := sbGit.SessionIdentity("nick", "beh01")
	if _, err := syncengine.Pull(ctx, work, "origin", "", "", id); err != nil {
		t.Fatalf("pull: %v", err)
	}
	n, err := syncengine.CommitsBehindMain(ctx, work, bare)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("after pull behind = %d, want 0", n)
	}
	mustS(t, os.WriteFile(filepath.Join(work, "local.md"), []byte("local\n"), 0o644))
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	mustS(t, c.Run(ctx, "add", "-A"))
	mustS(t, c.Run(ctx, "commit", "-m", "local work"))
	mustS(t, c.Run(ctx, "push", "origin", "client/nick"))
	tmp := filepath.Join(root, "merge")
	mustS(t, sbGit.Run(ctx, "", "clone", "--branch", "main", bare, tmp))
	hostID := sbGit.SessionIdentity("host", "beh01")
	hc := &sbGit.Cmd{Dir: tmp, Env: hostID.EnvVars()}
	mustS(t, hc.Run(ctx, "fetch", "origin", "client/nick"))
	mustS(t, hc.Run(ctx, "merge", "--no-ff", "-m", "merge nick", "FETCH_HEAD"))
	mustS(t, hc.Run(ctx, "push", "origin", "main"))
	n, err = syncengine.CommitsBehindMain(ctx, work, bare)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("after merge commit on main behind = %d, want 0", n)
	}
}

func TestPullAloneBringsTheCountToZero(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	bare, work := setupBehindRepos(t, ctx, root)
	advanceMainOnce(t, ctx, root, bare, "ahead\n", "ahead")
	id := sbGit.SessionIdentity("nick", "beh02")
	if _, err := syncengine.Pull(ctx, work, "origin", "", "", id); err != nil {
		t.Fatalf("pull: %v", err)
	}
	n, err := syncengine.CommitsBehindMain(ctx, work, bare)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("after pull behind = %d, want 0", n)
	}
}

func TestCommitsBehindMainDoesNotTouchWorkingTree(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	bare, work := setupBehindRepos(t, ctx, root)
	dirty := filepath.Join(work, "dirty.txt")
	mustS(t, os.WriteFile(dirty, []byte("keep me\n"), 0o644))
	advanceMainOnce(t, ctx, root, bare, "remote\n", "remote")
	if _, err := syncengine.CommitsBehindMain(ctx, work, bare); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dirty)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "keep me") {
		t.Fatalf("working tree touched during behind count")
	}
}
