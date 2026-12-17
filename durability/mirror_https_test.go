package durability_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/durability"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

func TestMirrorPushesOverTheTransportAGitHubMirrorIsStoredAs(t *testing.T) {
	ctx := context.Background()
	gittest.RequireBin(t)
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	stored, err := durability.NormalizeRemoteURL("git@github.com:org/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	storedAs, err := url.Parse(stored)
	if err != nil {
		t.Fatal(err)
	}
	if storedAs.Scheme != "https" {
		t.Fatalf("a GitHub mirror is now stored as %q; this test pushes over https and must follow it", stored)
	}

	bare := filepath.Join(root, "bare.git")
	work := filepath.Join(root, "work")
	must(t, sbGit.Run(ctx, "", "init", "--bare", bare))
	must(t, sbGit.Run(ctx, "", "clone", bare, work))
	c := &sbGit.Cmd{Dir: work, Env: sbGit.SessionIdentity("host", "mirr03").EnvVars()}
	must(t, os.WriteFile(filepath.Join(work, "f.txt"), []byte("x\n"), 0o644))
	must(t, c.Run(ctx, "add", "f.txt"))
	must(t, c.Run(ctx, "commit", "-m", "c"))
	must(t, c.Run(ctx, "branch", "-M", "main"))
	must(t, c.Run(ctx, "push", "origin", "main"))

	const token = "ghp_mirror-over-https"
	remote := gittest.StartHTTPSRemote(t, token)

	mirrorURL := storedAs.Scheme + "://" + strings.TrimPrefix(remote.URL, "https://")
	m := &durability.Mirror{Bare: bare, Config: durability.Config{RemoteURL: mirrorURL, Token: token}}
	if err := m.PushNow(ctx); err != nil {
		t.Fatalf("the mirror could not push over %s: %v", storedAs.Scheme, err)
	}
	if remote.AuthedPushes() == 0 {
		t.Fatal("the push never reached the remote as an authenticated receive-pack over TLS")
	}
	want, err := sbGit.Output(ctx, bare, "rev-parse", "main")
	if err != nil {
		t.Fatal(err)
	}
	got, err := sbGit.Output(ctx, remote.Bare, "rev-parse", "main")
	if err != nil || strings.TrimSpace(got) != strings.TrimSpace(want) {
		t.Fatalf("the https mirror holds main=%q (%v), want %q", got, err, want)
	}
}
