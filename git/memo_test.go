package git_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/git"
)

func TestBinReresolvesWhenTheGitHomeMoves(t *testing.T) {
	first := t.TempDir()
	t.Setenv("CLUB_HOME", first)
	git.ResetResolveForTest()
	t.Cleanup(git.ResetResolveForTest)

	binA, err := git.Bin()
	if err != nil {
		t.Skipf("bundled git unavailable: %v", err)
	}
	if !filepath.HasPrefix(binA, first) {
		t.Fatalf("resolved outside the configured home: %q not under %q", binA, first)
	}

	if err := os.RemoveAll(first); err != nil {
		t.Fatalf("remove first home: %v", err)
	}

	second := t.TempDir()
	t.Setenv("CLUB_HOME", second)

	binB, err := git.Bin()
	if err != nil {
		t.Fatalf("resolve under a new CLUB_HOME: %v", err)
	}
	if !filepath.HasPrefix(binB, second) {
		t.Fatalf("stale memo: resolved %q, want it under the new home %q", binB, second)
	}
	if _, err := os.Stat(binB); err != nil {
		t.Fatalf("resolved binary does not exist: %v", err)
	}
}
