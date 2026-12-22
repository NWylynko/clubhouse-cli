package sandbox_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

func TestAnInstallSweepsStagingFoldersLeftByAClubThatExitedMidInstall(t *testing.T) {
	newFakeSrt(t, "exit 0")
	clubHome := t.TempDir()
	parent := filepath.Dir(sandbox.ToolDir(clubHome))
	left := filepath.Join(parent, ".install-12345")
	if err := os.MkdirAll(filepath.Join(left, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(left, old, old); err != nil {
		t.Fatal(err)
	}
	mustInstall(t, clubHome)
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatalf("a staging folder an hour old was left behind (err=%v)", err)
	}
}
