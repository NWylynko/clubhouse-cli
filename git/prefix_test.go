package git_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nwylynko/clubhouse-cli/git"
)

func TestPrefixIsUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLUB_HOME", home)
	git.ResetResolveForTest()
	defer git.ResetResolveForTest()

	got, err := git.Prefix()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "git", git.Version+"-"+runtime.GOOS+"-"+runtime.GOARCH)
	if got != want {
		t.Fatalf("Prefix() = %q, want %q", got, want)
	}
}
