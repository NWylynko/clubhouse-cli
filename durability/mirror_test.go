package durability_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/durability"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

func TestMirrorOptionalAndAsync(t *testing.T) {
	ctx := context.Background()
	gittest.RequireBin(t)
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := filepath.Join(root, "bare.git")
	work := filepath.Join(root, "work")
	must(t, sbGit.Run(ctx, "", "init", "--bare", bare))
	must(t, sbGit.Run(ctx, "", "clone", bare, work))
	id := sbGit.SessionIdentity("host", "mirr01")
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	must(t, os.WriteFile(filepath.Join(work, "f.txt"), []byte("x\n"), 0o644))
	must(t, c.Run(ctx, "add", "f.txt"))
	must(t, c.Run(ctx, "commit", "-m", "c"))
	must(t, c.Run(ctx, "branch", "-M", "main"))
	must(t, c.Run(ctx, "push", "origin", "main"))

	off := &durability.Mirror{Bare: bare}
	off.Trigger(ctx)
	p, _, _ := off.Stats()
	if p != 0 {
		t.Fatal("disabled mirror should not push")
	}

	remote := filepath.Join(root, "github.git")
	must(t, sbGit.Run(ctx, "", "init", "--bare", remote))
	m := &durability.Mirror{Bare: bare, Config: durability.Config{RemoteURL: remote}}

	start := time.Now()
	m.Trigger(ctx)
	if time.Since(start) > 50*time.Millisecond {
		t.Fatalf("Trigger should return immediately, took %s", time.Since(start))
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		p, _, err := m.Stats()
		if p > 0 && err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("async push never completed: pushes=%d err=%v", p, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	out, err := sbGit.Output(ctx, remote, "rev-parse", "main")
	if err != nil || out == "" {
		t.Fatalf("mirror remote missing main: %v %q", err, out)
	}
}

func TestMirrorTokenNeverLandsInGitConfig(t *testing.T) {
	ctx := context.Background()
	gittest.RequireBin(t)
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := filepath.Join(root, "bare.git")
	work := filepath.Join(root, "work")
	must(t, sbGit.Run(ctx, "", "init", "--bare", bare))
	must(t, sbGit.Run(ctx, "", "clone", bare, work))
	id := sbGit.SessionIdentity("host", "mirr02")
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	must(t, os.WriteFile(filepath.Join(work, "f.txt"), []byte("x\n"), 0o644))
	must(t, c.Run(ctx, "add", "f.txt"))
	must(t, c.Run(ctx, "commit", "-m", "c"))
	must(t, c.Run(ctx, "branch", "-M", "main"))
	must(t, c.Run(ctx, "push", "origin", "main"))

	remote := filepath.Join(root, "github.git")
	must(t, sbGit.Run(ctx, "", "init", "--bare", remote))
	const token = "ghp_this-must-not-land-in-git-config"
	m := &durability.Mirror{Bare: bare, Config: durability.Config{
		RemoteURL: remote, Token: token,
	}}
	if err := m.PushNow(ctx); err != nil {
		t.Fatal(err)
	}
	url, err := sbGit.Output(ctx, bare, "config", "--get", "remote.clubhouse-durability.url")
	if err != nil {
		t.Fatal(err)
	}
	url = strings.TrimSpace(url)
	if strings.Contains(url, token) {
		t.Fatalf("mirror token persisted in git config: %q", url)
	}
	if url != remote {
		t.Fatalf("remote url = %q, want the token-free %q", url, remote)
	}
	if err := m.PushNow(ctx); err != nil {
		t.Fatalf("second push failed (token should still come from Config): %v", err)
	}
	p, _, _ := m.Stats()
	if p != 2 {
		t.Fatalf("pushes=%d, want 2", p)
	}
}

func TestMirrorPushWithoutTokenNamesTheEnvVars(t *testing.T) {
	ctx := context.Background()
	gittest.RequireBin(t)
	root := t.TempDir()
	bare := filepath.Join(root, "bare.git")
	must(t, sbGit.Run(ctx, "", "init", "--bare", bare))
	m := &durability.Mirror{Bare: bare, Config: durability.Config{
		RemoteURL: "https://github.com/org/repo.git",
	}}
	err := m.PushNow(ctx)
	if err == nil {
		t.Fatal("expected an error naming GITHUB_TOKEN / GH_TOKEN")
	}
	msg := err.Error()
	if !strings.Contains(msg, "GITHUB_TOKEN") || !strings.Contains(msg, "GH_TOKEN") {
		t.Fatalf("error must name which variables to set, got: %v", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheMirrorFastForwardsAndNeverOverwritesCommits(t *testing.T) {
	ctx := context.Background()
	dripHome(t)
	bare := hostBareWithMain(t)
	remote := filepath.Join(t.TempDir(), "backup.git")
	must(t, sbGit.Run(ctx, "", "init", "--bare", remote))
	m := &durability.Mirror{Bare: bare, Config: durability.Config{RemoteURL: remote}}
	head := func(repo string) string {
		out, err := sbGit.Output(ctx, repo, "rev-parse", "main")
		must(t, err)
		return strings.TrimSpace(out)
	}
	commit := func(repo, name string) {
		dir := t.TempDir()
		must(t, sbGit.Run(ctx, "", "clone", "-q", "-b", "main", repo, dir))
		c := &sbGit.Cmd{Dir: dir, Env: sbGit.SessionIdentity("host", "mirr04").EnvVars()}
		must(t, c.Run(ctx, "commit", "-q", "--allow-empty", "-m", name))
		must(t, c.Run(ctx, "push", "-q", "origin", "main"))
	}

	must(t, m.PushNow(ctx))
	commit(bare, "session work")
	must(t, m.PushNow(ctx))
	if got, want := head(remote), head(bare); got != want {
		t.Fatalf("the mirror did not fast-forward: %s, want %s", got, want)
	}

	commit(remote, "someone else's work")
	commit(bare, "more session work")
	theirs := head(remote)
	err := m.PushNow(ctx)
	if durability.Classify(err) != controlplane.MirrorRejected {
		t.Fatalf("err = %v, want a rejected push", err)
	}
	if got := head(remote); got != theirs {
		t.Fatalf("the mirror overwrote someone else's commit: main is %s, want %s", got, theirs)
	}
}
