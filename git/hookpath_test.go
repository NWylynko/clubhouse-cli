package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAProjectHookFindsToolsOnTheUsersPath(t *testing.T) {
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "node"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	repo := t.TempDir()
	ctx := context.Background()
	if err := Run(ctx, repo, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(repo, ".husky")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\nnode -e 'process.exit(0)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, repo, "config", "core.hooksPath", ".husky"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.js"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, repo, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if err := (&Cmd{Dir: repo, ProjectHooks: true}).Run(ctx, "commit", "-q", "-m", "init"); err != nil {
		t.Fatalf("the hook could not find node on the user's PATH: %v", err)
	}
}

func TestGitStillHasAPathWhenTheUsersIsEmpty(t *testing.T) {
	t.Setenv("PATH", "")
	for _, kv := range Env() {
		if strings.HasPrefix(kv, "PATH=") && kv != "PATH=/usr/bin:/bin" {
			t.Fatalf("empty PATH gave %q", kv)
		}
	}
}

func TestClubsOwnGitSkipsTheProjectsHooksUnlessAsked(t *testing.T) {
	repo := t.TempDir()
	ctx := context.Background()
	if err := Run(ctx, repo, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".husky"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".husky", "pre-commit"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, repo, "config", "core.hooksPath", ".husky"); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, repo, "commit", "-q", "--allow-empty", "-m", "club: bookkeeping"); err != nil {
		t.Fatalf("club's own commit ran the project's failing hook: %v", err)
	}
	if err := (&Cmd{Dir: repo, ProjectHooks: true}).Run(ctx, "commit", "-q", "--allow-empty", "-m", "asked for"); err == nil {
		t.Fatal("a commit the user asked for should run the project's hooks")
	}
}
