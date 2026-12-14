package canonical

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

var tid = sbGit.Identity{Name: "tester", Email: "tester@example.invalid"}

func g(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := (&sbGit.Cmd{Dir: dir, Env: tid.EnvVars()}).Output(context.Background(), args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func commitFile(t *testing.T, dir, rel, body, msg string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	g(t, dir, "add", rel)
	g(t, dir, "commit", "-q", "-m", msg)
}

func userRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	g(t, dir, "init", "-q", "-b", "main")
	commitFile(t, dir, "index.js", "one\n", "first")
	commitFile(t, dir, "index.js", "two\n", "second")
	g(t, dir, "checkout", "-q", "-b", "feature")
	commitFile(t, dir, "feature.js", "f\n", "feature work")
	g(t, dir, "checkout", "-q", "main")
	g(t, dir, "tag", "v1")
	return dir
}

func repoState(t *testing.T, dir string) string {
	t.Helper()
	return g(t, dir, "for-each-ref") + "\n" + g(t, dir, "symbolic-ref", "HEAD") + "\n" + g(t, dir, "status", "--porcelain") +
		"\n" + g(t, dir, "remote", "-v")
}

func TestASessionSeededFromARepoStartsAtTheirExactCommitWithItsHistory(t *testing.T) {
	ctx := context.Background()
	src := userRepo(t)
	before := repoState(t, src)
	root := t.TempDir()

	h, err := CreateFromRepo(ctx, filepath.Join(root, BareDir), filepath.Join(root, WorkDir), "abc123", src, "main")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := g(t, h.Bare, "rev-parse", "main"), g(t, src, "rev-parse", "main"); got != want {
		t.Fatalf("session main is %s, want their main %s", got, want)
	}
	if got := g(t, h.Bare, "log", "--format=%s", "main"); got != "second\nfirst" {
		t.Fatalf("history: %q", got)
	}
	if refs := g(t, h.Bare, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main" {
		t.Fatalf("only the shared branch comes over, as main — no other branches, no tags: %q", refs)
	}
	if body, _ := os.ReadFile(filepath.Join(h.Work, "index.js")); string(body) != "two\n" {
		t.Fatalf("work tree: %q", body)
	}
	if _, err := os.Stat(filepath.Join(h.Work, "README.md")); err == nil {
		t.Fatal("no session README commit when seeding from a repo")
	}
	if after := repoState(t, src); after != before {
		t.Fatalf("seeding changed the source repo:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	root2 := t.TempDir()
	h2, err := CreateFromRepo(ctx, filepath.Join(root2, BareDir), filepath.Join(root2, WorkDir), "abc124", src, "feature")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := g(t, h2.Bare, "rev-parse", "main"), g(t, src, "rev-parse", "feature"); got != want {
		t.Fatalf("seeding another branch: main %s, want %s", got, want)
	}
}

func TestANormalSessionStillStartsFromTheSessionReadmeCommit(t *testing.T) {
	root := t.TempDir()
	h, err := CreateAt(context.Background(), filepath.Join(root, BareDir), filepath.Join(root, WorkDir), "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if got := g(t, h.Bare, "log", "--format=%s", "main"); got != "start session abc123" {
		t.Fatalf("history: %q", got)
	}
	if body, _ := os.ReadFile(filepath.Join(h.Work, "README.md")); string(body) != SeedReadme("abc123") {
		t.Fatalf("README: %q", body)
	}
}
