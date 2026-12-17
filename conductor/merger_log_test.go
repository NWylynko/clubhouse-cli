package conductor_test

import (
	"bytes"
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/logx"
)

func TestMergerLogsAIResolutionByDefault(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	pin := "logm01"

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)

	seedID := sbGit.SessionIdentity("host", pin)
	seed := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: seedID.EnvVars()}
	writeCommitPush(t, ctx, sc, seed, "app.txt", "base line\n", "seed", "main")

	alice := filepath.Join(t.TempDir(), "alice")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, alice); err != nil {
		t.Fatal(err)
	}
	ac := &sbGit.Cmd{Dir: alice, Env: sbGit.SessionIdentity("alice", pin).EnvVars()}
	if err := ac.Run(ctx, "checkout", "-B", "client/alice", "origin/main"); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, ctx, ac, alice, "app.txt", "alice line\n", "alice edit", "client/alice")
	writeCommitPush(t, ctx, sc, seed, "app.txt", "main line\n", "main edit", "main")

	var buf bytes.Buffer
	logx.SetOutput(&buf)
	defer logx.SetOutput(os.Stderr)
	defer logx.SetLevel(logx.SetLevel(logx.LevelInfo))

	merger := &conductor.Merger{
		Host:    box,
		ID:      sbGit.SessionIdentity("conductor", pin),
		Harness: "claude",
		Resolve: func(ctx context.Context, workDir, branch, intent string, conflicted []string) (map[string]string, error) {
			out := map[string]string{}
			for _, p := range conflicted {
				out[p] = "resolved line\n"
			}
			return out, nil
		},
	}
	if err := merger.Tick(ctx); err != nil {
		t.Fatalf("merger tick: %v", err)
	}

	got := buf.String()
	if merger.HarnessCalls.Load() == 0 {
		t.Fatalf("resolver was never invoked; log:\n%s", got)
	}
	if !strings.Contains(got, "claude resolving") && !strings.Contains(got, "claude resolved") {
		t.Fatalf("expected visible AI-resolution log at default level, got:\n%s", got)
	}
	if !strings.Contains(got, "client/alice") {
		t.Fatalf("expected the conflicting branch named in the log, got:\n%s", got)
	}
}
