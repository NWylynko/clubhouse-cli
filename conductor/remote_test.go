package conductor_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func TestRemoteSetupScaffoldsOntoTheBoxCanonical(t *testing.T) {
	ctx := context.Background()
	pin := "boxset"

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	url, err := box.StartServer()
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)
	if err := conductor.WriteBrief(ctx, box, sbGit.SessionIdentity("host", pin), "a vite app with tailwind"); err != nil {
		t.Fatal(err)
	}

	rc, err := canonical.OpenRemote(ctx, filepath.Join(t.TempDir(), "replica"), pin, url)
	if err != nil {
		t.Fatal(err)
	}
	setup := &conductor.Setup{
		Host: rc, ID: sbGit.SessionIdentity("conductor", pin),
		Agent: func(_ context.Context, dir, prompt string, _ func(string)) error {
			if !strings.Contains(prompt, "a vite app with tailwind") {
				t.Errorf("elector's setup role did not read the box's brief: %q", prompt)
			}
			return os.WriteFile(filepath.Join(dir, "package.json"),
				[]byte(`{"scripts":{"dev":"vite"}}`), 0o644)
		},
	}
	if err := rc.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := setup.Tick(ctx); err != nil {
		t.Fatalf("remote setup tick: %v", err)
	}

	verify := filepath.Join(t.TempDir(), "verify")
	if err := sbGit.Run(ctx, "", "clone", "--branch", "main", url, verify); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(verify, "package.json")); err != nil {
		t.Fatalf("the scaffold never reached the box's canonical: %v", err)
	}
	if _, err := os.Stat(filepath.Join(verify, ".club", "setup.done")); err != nil {
		t.Fatalf("no done-marker on the box's main: %v", err)
	}
}

func TestRemoteConductorResolvesConflictOntoBox(t *testing.T) {
	ctx := context.Background()
	pin := "boxpin"

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	url, err := box.StartServer()
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)

	aliceID := sbGit.SessionIdentity("alice", pin)
	aliceWork := filepath.Join(t.TempDir(), "alice")
	if err := syncengine.CloneClient(ctx, url, aliceWork, "client/alice", aliceID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(aliceWork, "README.md"), []byte("alice's version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncengine.Push(ctx, aliceWork, "client/alice", "origin", "alice rewrites README", aliceID); err != nil {
		t.Fatal(err)
	}

	advance := filepath.Join(t.TempDir(), "advance")
	if err := sbGit.Run(ctx, "", "clone", "--branch", "main", url, advance); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(advance, "README.md"), []byte("boss's version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ac := &sbGit.Cmd{Dir: advance, Env: sbGit.SessionIdentity("boss", pin).EnvVars()}
	for _, args := range [][]string{{"add", "README.md"}, {"commit", "-m", "boss edits README"}, {"push", "origin", "main"}} {
		if err := ac.Run(ctx, args...); err != nil {
			t.Fatalf("advance main %v: %v", args, err)
		}
	}

	rc, err := canonical.OpenRemote(ctx, filepath.Join(t.TempDir(), "replica"), pin, url)
	if err != nil {
		t.Fatal(err)
	}
	resolved := "resolved by the elector's harness\n"
	merger := &conductor.Merger{
		Host: rc,
		ID:   sbGit.SessionIdentity("conductor", pin),
		Resolve: func(_ context.Context, _, branch, intent string, conflicted []string) (map[string]string, error) {
			if branch != "client/alice" || !strings.Contains(intent, "README") {
				t.Errorf("resolver got branch=%q intent=%q", branch, intent)
			}
			out := map[string]string{}
			for _, p := range conflicted {
				out[p] = resolved
			}
			return out, nil
		},
	}

	for i := 0; i < 8; i++ {
		if err := rc.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if err := merger.Tick(ctx); err != nil {
			t.Fatalf("remote merger tick: %v", err)
		}
		ahead, err := rc.BranchesAheadOfMain(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(ahead) == 0 {
			break
		}
	}

	if merger.HarnessCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 harness/resolver call, got %d", merger.HarnessCalls.Load())
	}

	verify := filepath.Join(t.TempDir(), "verify")
	if err := sbGit.Run(ctx, "", "clone", "--branch", "main", url, verify); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(verify, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "<<<<<<<") {
		t.Fatalf("conflict markers left on the box's main:\n%s", body)
	}
	if string(body) != resolved {
		t.Fatalf("box main README = %q, want %q", body, resolved)
	}
}
