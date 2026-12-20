package syncengine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func TestClubsExcludeBlockKeepsTheUsersOwnLinesAndIsRewrittenInPlace(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	work := t.TempDir()
	mustS(t, sbGit.Run(ctx, work, "init", "-q"))
	exclude := filepath.Join(work, ".git", "info", "exclude")
	mustS(t, os.MkdirAll(filepath.Dir(exclude), 0o755))
	mustS(t, os.WriteFile(exclude, []byte("my-scratch/\n"), 0o644))

	mustS(t, syncengine.WriteExclude(ctx, work))
	writeTree(t, work, map[string]string{"game/ProjectSettings/ProjectVersion.txt": "m_EditorVersion: 6000.0.1f1\n"})
	mustS(t, syncengine.WriteExclude(ctx, work))

	body, err := os.ReadFile(exclude)
	mustS(t, err)
	got := string(body)
	if !strings.HasPrefix(got, "my-scratch/\n") {
		t.Fatalf("the user's own exclude line was not kept first:\n%s", got)
	}
	if n := strings.Count(got, "# >>> club"); n != 1 {
		t.Fatalf("club's block appears %d times, want once:\n%s", n, got)
	}
	for _, want := range []string{"\n.godot/\n", "\n/game/Library/\n", "\n/game/Temp/\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("exclude is missing %q:\n%s", strings.TrimSpace(want), got)
		}
	}
	if strings.Contains(got, "\nLibrary/\n") || strings.Contains(got, "\n/Library/\n") {
		t.Fatalf("Unity's Library/ is ignored outside the Unity project at game/:\n%s", got)
	}
}
