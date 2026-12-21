package syncengine_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func TestSyncConcludesAConflictResolvedToExactlyHead(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	bare := seedMain(t, ctx, root)

	m0 := filepath.Join(root, "m0")
	id0 := sbGit.SessionIdentity("m0", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, m0, "client/m0", id0))
	m1 := filepath.Join(root, "m1")
	id1 := sbGit.SessionIdentity("m1", "pull01")
	mustS(t, syncengine.CloneClient(ctx, bare, m1, "client/m1", id1))

	mustS(t, os.WriteFile(filepath.Join(m0, "app.txt"), []byte("A\n"), 0o644))
	_, err := syncengine.Sync(ctx, m0, "client/m0", "origin", "", "m0 writes A", id0)
	mustS(t, err)
	mustS(t, sbGit.Run(ctx, bare, "update-ref", "refs/heads/main", "refs/heads/client/m0"))

	mustS(t, os.WriteFile(filepath.Join(m1, "app.txt"), []byte("B\n"), 0o644))
	_, err = syncengine.Sync(ctx, m1, "client/m1", "origin", "", "m1 writes B", id1)
	var conflict *syncengine.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("want a conflict on app.txt, got %v", err)
	}

	mustS(t, os.WriteFile(filepath.Join(m1, "app.txt"), []byte("B\n"), 0o644))
	for i := range 2 {
		if _, err := syncengine.Sync(ctx, m1, "client/m1", "origin", "", "keep mine", id1); err != nil {
			t.Fatalf("sync %d after keeping my side: %v", i+1, err)
		}
	}

	if _, err := os.Stat(filepath.Join(m1, ".git", "MERGE_HEAD")); err == nil {
		t.Fatal("MERGE_HEAD is still there after a successful sync")
	}
	mainTip, err := sbGit.Output(ctx, bare, "rev-parse", "main")
	mustS(t, err)
	if sbGit.Run(ctx, bare, "merge-base", "--is-ancestor", strings.TrimSpace(mainTip), "client/m1") != nil {
		t.Fatal("client/m1 on the hub does not contain main: the merge was never concluded")
	}
	got, err := sbGit.Output(ctx, bare, "show", "client/m1:app.txt")
	mustS(t, err)
	if got != "B\n" {
		t.Fatalf("client/m1 app.txt = %q, want the kept side %q", got, "B\n")
	}
}
