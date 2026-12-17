package gitserver_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

func TestOnlyAPushCountsAsGitActivity(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	dir := t.TempDir()
	bare := filepath.Join(dir, "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	s := &gitserver.Server{Bare: bare}
	u, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	work := filepath.Join(dir, "work")
	if err := sbGit.Run(ctx, "", "clone", u, work); err != nil {
		t.Fatal(err)
	}
	if got := s.Pushes(); got != 0 {
		t.Fatalf("a clone counted as %d push(es)", got)
	}
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "a.txt"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-m", "a"},
		{"push", "origin", "HEAD:refs/heads/main"},
	} {
		if err := sbGit.Run(ctx, work, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	if got := s.Pushes(); got < 1 {
		t.Fatalf("a push counted as %d", got)
	}
}
