package conductor_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func TestMergerHealsCommittedConflictMarkers(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	pin := "heal01"

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)

	seed := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	writeCommitPush(t, ctx, sc, seed, "page.txt", "base\n", "seed", "main")

	client := filepath.Join(t.TempDir(), "client")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, client); err != nil {
		t.Fatal(err)
	}
	cc := &sbGit.Cmd{Dir: client, Env: sbGit.SessionIdentity("client", pin).EnvVars()}
	if err := cc.Run(ctx, "checkout", "-B", "client/host", "origin/main"); err != nil {
		t.Fatal(err)
	}
	marker := "line1\n<<<<<<< HEAD\nred\n=======\nblue\n>>>>>>> origin/main\nline2\n"
	writeCommitPush(t, ctx, cc, client, "page.txt", marker, "make it red", "client/host")

	merger := &conductor.Merger{
		Host:    box,
		ID:      sbGit.SessionIdentity("conductor", pin),
		Harness: "claude",
		Resolve: func(ctx context.Context, workDir, branch, intent string, conflicted []string) (map[string]string, error) {
			out := map[string]string{}
			for _, p := range conflicted {
				out[p] = "line1\nred\nline2\n"
			}
			return out, nil
		},
	}
	for i := 0; i < 2; i++ {
		if err := merger.Tick(ctx); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}

	got := readMain(ctx, t, box, "page.txt")
	if strings.Contains(got, "<<<<<<<") || strings.Contains(got, ">>>>>>>") {
		t.Fatalf("main still carries conflict markers after heal:\n%s", got)
	}
	if merger.HarnessCalls.Load() == 0 {
		t.Fatalf("expected the harness resolver to be invoked to heal the markers")
	}
}
