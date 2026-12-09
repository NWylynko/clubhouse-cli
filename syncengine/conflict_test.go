package syncengine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func TestAConflictingSyncNamesTheFilesNotTheGitCommand(t *testing.T) {
	ctx := context.Background()
	id := sbGit.SessionIdentity("alice", "cnf123")
	seed := t.TempDir()
	c := &sbGit.Cmd{Dir: seed, Env: id.EnvVars()}
	write := func(dir, rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must := func(c *sbGit.Cmd, args ...string) {
		t.Helper()
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	must(c, "init", "-b", "main")
	write(seed, "page.html", "<h1>hello</h1>\n")
	write(seed, "other.txt", "untouched\n")
	must(c, "add", "-A")
	must(c, "commit", "-m", "seed")
	origin := filepath.Join(t.TempDir(), "origin.git")
	if err := sbGit.Run(ctx, "", "clone", "--bare", seed, origin); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "work")
	if err := syncengine.CloneClient(ctx, origin, work, "client/alice", id); err != nil {
		t.Fatal(err)
	}

	write(seed, "page.html", "<h1>hello from bob</h1>\n")
	must(c, "commit", "-am", "bob")
	must(c, "push", origin, "main")
	write(work, "page.html", "<h1>hello from alice</h1>\n")

	_, err := syncengine.Sync(ctx, work, "client/alice", "origin", "", "alice's heading", id)
	if err == nil {
		t.Fatal("a conflicting sync succeeded")
	}
	msg := err.Error()
	if !strings.Contains(msg, "page.html") {
		t.Fatalf("the conflict error does not name the conflicted file:\n%s", msg)
	}
	if strings.Contains(msg, "other.txt") {
		t.Fatalf("the conflict error names a file that did not conflict:\n%s", msg)
	}
	if strings.Contains(msg, "git merge") || strings.Contains(msg, "exit status") {
		t.Fatalf("the conflict error still carries the raw git command:\n%s", msg)
	}
}
