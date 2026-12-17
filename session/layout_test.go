package session_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/session"
)

func bareWithMain(t *testing.T, dir string) string {
	t.Helper()
	ctx := context.Background()
	src := t.TempDir()
	c := &sbGit.Cmd{Dir: src, Env: sbGit.SessionIdentity("t", "lay").EnvVars()}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "first"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sbGit.Run(ctx, "", "clone", "-q", "--bare", src, dir); err != nil {
		t.Fatal(err)
	}
	sha, err := sbGit.Output(ctx, dir, "rev-parse", "main")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(sha)
}

func TestMigrateLayoutMovesAnOldFolderToMain(t *testing.T) {
	gittest.RequireBin(t)
	for name, legacy := range map[string]string{
		"the starter's canonical/":  filepath.Join("canonical", "bare.git"),
		"a member's mirror/":        "mirror",
		"a promoted canonical-new/": filepath.Join("canonical-new", "bare.git"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CLUB_HOME", t.TempDir())
			sbGit.ResetResolveForTest()
			p := session.ForPin("lay001")
			want := bareWithMain(t, filepath.Join(p.Root, legacy))
			if err := os.MkdirAll(filepath.Join(p.Work, "keep"), 0o755); err != nil {
				t.Fatal(err)
			}

			moved, err := session.MigrateLayout("lay001")
			if err != nil || !moved {
				t.Fatalf("MigrateLayout = (%v, %v), want (true, nil)", moved, err)
			}
			got, err := sbGit.Output(context.Background(), p.Main, "rev-parse", "main")
			if err != nil || strings.TrimSpace(got) != want {
				t.Fatalf("main/ holds %q (%v), want the old copy's main %s", got, err, want)
			}
			for _, old := range []string{"canonical", "canonical-new", "mirror", "replica"} {
				if _, err := os.Stat(filepath.Join(p.Root, old)); !os.IsNotExist(err) {
					t.Fatalf("%s/ is still there after the move", old)
				}
			}
			if _, err := os.Stat(filepath.Join(p.Work, "keep")); err != nil {
				t.Fatalf("the move touched work/: %v", err)
			}
			if again, err := session.MigrateLayout("lay001"); err != nil || again {
				t.Fatalf("a second MigrateLayout = (%v, %v), want (false, nil)", again, err)
			}
		})
	}
}

func TestMigrateLayoutRefusesAnOldFolderWithNoCopyOfMain(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	p := session.ForPin("lay002")
	if err := os.MkdirAll(filepath.Join(p.Root, "canonical", "bare.git"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := session.MigrateLayout("lay002")
	if err == nil {
		t.Fatal("an old folder with nothing to keep was accepted")
	}
	for _, want := range []string{"older club", p.Work, "join again"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal does not say %q: %v", want, err)
		}
	}
	if _, serr := os.Stat(filepath.Join(p.Root, "canonical")); serr != nil {
		t.Fatalf("the refusal removed what it refused to touch: %v", serr)
	}
}
