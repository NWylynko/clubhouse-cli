package sandbox_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

// The conductor checks for srt before every claude it starts. If its first
// check runs while setup is still installing srt, the merge after the install
// lands must run under srt.
func TestAConductorThatStartsDuringAnInstallUsesSrtOnceItLands(t *testing.T) {
	r := newFakeSrt(t, `[ "$1" = --settings ] && [ -f "$2" ] && [ "$3" = -- ] || exit 9; exit 0`)
	r.delay = 400 * time.Millisecond
	t.Setenv("PATH", t.TempDir())
	clubHome := t.TempDir()

	installed := make(chan error, 1)
	go func() { installed <- sandbox.Ensure(context.Background(), clubHome) }()
	time.Sleep(100 * time.Millisecond)
	if st := sandbox.Detect(context.Background(), clubHome); st.Usable {
		t.Fatalf("mid-install, Detect = %+v; the copy isn't in yet", st)
	}
	if err := <-installed; err != nil {
		t.Fatal(err)
	}
	if st := sandbox.Detect(context.Background(), clubHome); !st.Usable || st.Srt != pinnedSrt(clubHome) {
		t.Fatalf("after the install landed, Detect = %+v, want club's pinned copy, usable", st)
	}
}

// A check that failed (bwrap missing, say) is looked at again after a short
// while, so fixing the machine or a landed install takes effect without
// restarting the session, while a failing probe still isn't rerun before
// every claude.
func TestAFailedSrtCheckIsCheckedAgainLater(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("srt is not used on Windows")
	}
	bin := t.TempDir()
	broken := filepath.Join(t.TempDir(), "broken")
	if err := os.WriteFile(broken, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	writeStub(t, bin, "srt", `[ -f `+broken+` ] && { echo "bwrap: setting up uid map: Permission denied" >&2; exit 1; }; exit 0`)
	t.Setenv("PATH", bin)
	clubHome := t.TempDir()

	if st := sandbox.Detect(context.Background(), clubHome); st.Usable {
		t.Fatalf("Detect = %+v, want unusable while broken", st)
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if st := sandbox.Detect(context.Background(), clubHome); st.Usable {
		t.Fatalf("a failed check was rerun at once (%+v); it should wait a while", st)
	}
	t.Cleanup(sandbox.SetDetectRetryForTest(0))
	if st := sandbox.Detect(context.Background(), clubHome); !st.Usable {
		t.Fatalf("once the machine was fixed, Detect = %+v, want usable", st)
	}
}

// A club that exits mid-install (a scripted share's parent, say) leaves its
// staging folder; the next install sweeps old ones.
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
