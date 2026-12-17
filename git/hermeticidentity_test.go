package git_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/git"
)

func TestACommitWithNoCallerIdentityIsStillHermetic(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	mustGit(t, ctx, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, ctx, dir, "add", "-A")
	mustGit(t, ctx, dir, "commit", "-m", "seed")

	got := showAuthor(t, ctx, dir)
	if got != git.HermeticIdentity.Name+" <"+git.HermeticIdentity.Email+">" {
		t.Errorf("a commit with no caller identity was authored by %q,\n"+
			"which means it came from this machine's account rather than from the\n"+
			"hermetic base — the same command would produce a different author elsewhere,\n"+
			"and none at all on a machine with no GECOS entry.\nwant %s <%s>",
			got, git.HermeticIdentity.Name, git.HermeticIdentity.Email)
	}
}

func TestACallerIdentityStillWins(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	mustGit(t, ctx, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, ctx, dir, "add", "-A")

	id := git.SessionIdentity("alice", "abc123")
	c := &git.Cmd{Dir: dir, Env: id.EnvVars()}
	if err := c.Run(ctx, "commit", "-m", "alice's work"); err != nil {
		t.Fatal(err)
	}
	if got, want := showAuthor(t, ctx, dir), id.Name+" <"+id.Email+">"; got != want {
		t.Errorf("the session identity did not win over the hermetic base: got %q, want %q", got, want)
	}
}

func mustGit(t *testing.T, ctx context.Context, dir string, args ...string) {
	t.Helper()
	if err := git.Run(ctx, dir, args...); err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
}

func showAuthor(t *testing.T, ctx context.Context, dir string) string {
	t.Helper()
	out, err := git.Output(ctx, dir, "log", "-1", "--pretty=%an <%ae>")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}
