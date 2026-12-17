package git_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"time"

	"github.com/nwylynko/clubhouse-cli/git"
)

func TestHermeticIgnoresHostileGitconfig(t *testing.T) {
	ctx := context.Background()
	requireBin(t)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLUB_HOME", filepath.Join(home, ".club"))
	git.ResetResolveForTest()
	t.Cleanup(git.ResetResolveForTest)

	hostile := filepath.Join(home, ".gitconfig")
	cfg := `[merge]
	conflictstyle = diff3
	tool = evil
[merge "evil"]
	name = evil driver
	driver = true
[rerere]
	enabled = true
	autoupdate = true
[core]
	autocrlf = true
`
	if err := os.WriteFile(hostile, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	a := mergeOnce(t, ctx, home, "run-a")
	b := mergeOnce(t, ctx, home, "run-b")
	if a != b {
		t.Fatalf("merge not deterministic across runs:\n--- a ---\n%s\n--- b ---\n%s", a, b)
	}
	if !strings.Contains(a, "<<<<<<<") {
		t.Fatalf("expected conflict markers in merge output, got:\n%s", a)
	}
	if strings.Contains(a, "|||||||") {
		t.Fatalf("hostile conflictstyle=diff3 leaked into merge:\n%s", a)
	}
}

func mergeOnce(t *testing.T, ctx context.Context, home, label string) string {
	t.Helper()
	root := filepath.Join(home, "merges", label)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	base := filepath.Join(root, "base")
	must(t, git.Run(ctx, "", "init", "--bare", base))

	work := filepath.Join(root, "work")
	must(t, git.Run(ctx, "", "clone", base, work))

	id := []string{
		"GIT_AUTHOR_NAME=club",
		"GIT_AUTHOR_EMAIL=slop@test.local",
		"GIT_COMMITTER_NAME=club",
		"GIT_COMMITTER_EMAIL=slop@test.local",
		"GIT_AUTHOR_DATE=2020-01-01T00:00:00 +0000",
		"GIT_COMMITTER_DATE=2020-01-01T00:00:00 +0000",
	}
	write := func(path, body string) {
		if err := os.WriteFile(filepath.Join(work, path), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) {
		c := &git.Cmd{Dir: work, Env: id}
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}

	write("f.txt", "line1\nline2\nline3\n")
	run("add", "f.txt")
	run("commit", "-m", "base")
	run("branch", "-M", "main")
	run("push", "origin", "main")

	run("checkout", "-b", "alice")
	write("f.txt", "line1\nalice\nline3\n")
	run("add", "f.txt")
	run("commit", "-m", "alice")
	run("push", "origin", "alice")

	run("checkout", "main")
	run("checkout", "-b", "bob")
	write("f.txt", "line1\nbob\nline3\n")
	run("add", "f.txt")
	run("commit", "-m", "bob")

	c := &git.Cmd{Dir: work, Env: id}
	_ = c.Run(ctx, "merge", "--no-ff", "--no-commit", "origin/alice")
	body, err := os.ReadFile(filepath.Join(work, "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestBundledVersion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	requireBin(t)
	out, err := git.Output(ctx, "", "--version")
	if err != nil {
		t.Fatalf("bundled git resolved but would not run: %v", err)
	}
	if !strings.Contains(out, git.Version) {
		t.Fatalf("want version containing %s, got %q", git.Version, out)
	}
}

func TestMergeDeterminismRepeated(t *testing.T) {
	ctx := context.Background()
	requireBin(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLUB_HOME", filepath.Join(home, ".club"))
	git.ResetResolveForTest()
	t.Cleanup(git.ResetResolveForTest)

	var first string
	for i := 0; i < 3; i++ {
		got := mergeOnce(t, ctx, home, fmt.Sprintf("det-%d", i))
		if i == 0 {
			first = got
			continue
		}
		if got != first {
			t.Fatalf("run %d diverged from run 0", i)
		}
	}
}

func requireBin(t testing.TB) {
	t.Helper()
	if _, err := git.Bin(); err != nil {
		t.Fatalf("%v\nrun `make fetch-git`", err)
	}
}
