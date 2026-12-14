package hoststart

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/session"
)

func TestABoxSeededFromTheLiveGitKeepsTheHistorySoSyncBackStillFastForwards(t *testing.T) {
	ctx := context.Background()
	t.Setenv("CLUB_HOME", t.TempDir())
	id := sbGit.Identity{Name: "tester", Email: "tester@example.invalid"}
	git := func(dir string, args ...string) string {
		out, err := (&sbGit.Cmd{Dir: dir, Env: id.EnvVars()}).Output(ctx, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(out)
	}
	src := t.TempDir()
	git(src, "init", "-q", "-b", "main")
	for i, body := range []string{"one\n", "two\n"} {
		if err := os.WriteFile(filepath.Join(src, "index.js"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		git(src, "add", "-A")
		git(src, "commit", "-q", "-m", []string{"first", "second"}[i])
	}
	tip := git(src, "rev-parse", "HEAD")

	laptop := t.TempDir()
	host, err := canonical.CreateFromRepo(ctx, filepath.Join(laptop, canonical.BareDir), filepath.Join(laptop, canonical.WorkDir), "box123", src, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := conductor.WriteContracts(ctx, host, sbGit.SessionIdentity("club", "box123")); err != nil {
		t.Fatal(err)
	}
	laptopMain := git(host.Bare, "rev-parse", "main")

	boxHost, err := SeedFromRemote(ctx, session.ForPin("box123"), "box123", host.Bare)
	if err != nil {
		t.Fatal(err)
	}
	if got := git(boxHost.Bare, "rev-parse", "main"); got != laptopMain {
		t.Fatalf("the box's main is %s, the laptop's was %s — the history must come over unchanged", got, laptopMain)
	}
	if err := (&sbGit.Cmd{Dir: boxHost.Bare}).Run(ctx, "merge-base", "--is-ancestor", tip, "main"); err != nil {
		t.Fatal("their commit is an ancestor of the box's main, so syncing back into their folder fast-forwards")
	}
}
