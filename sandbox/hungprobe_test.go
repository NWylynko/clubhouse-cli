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

func TestAHungProbeDelaysSetupNoLongerThanItsTimeout(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the probes run on Linux")
	}
	bin := t.TempDir()
	hang := "#!/bin/sh\n/bin/sleep 60 &\n/bin/sleep 60\n"
	for _, name := range []string{"node", "bwrap", "srt"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(hang), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"socat", "rg"} {
		writeStub(t, bin, name, "exit 0")
	}
	t.Setenv("PATH", bin)
	t.Setenv("CLUB_SANDBOX", "")
	t.Cleanup(sandbox.IgnoreContainerForTest())
	t.Cleanup(sandbox.UseSrtPackageForTest(t.TempDir()))
	t.Cleanup(sandbox.SetProbeTimeoutsForTest(300*time.Millisecond, 300*time.Millisecond))

	start := time.Now()
	r := sandbox.Diagnose(context.Background(), sandbox.Here(t.TempDir()))
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("a hung node held Diagnose for %s (timeout 300ms): %+v", d, r)
	}
	if r.Case != sandbox.NoNode {
		t.Fatalf("a node that never answers should count as no usable node: %+v", r)
	}

	writeStub(t, bin, "node", `[ "$1" = --version ] && echo v22.12.0 && exit 0; /bin/sleep 60 & /bin/sleep 60`)
	start = time.Now()
	r = sandbox.Diagnose(context.Background(), sandbox.Here(t.TempDir()))
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("a hung bwrap probe held Diagnose for %s (timeout 300ms): %+v", d, r)
	}
	if r.Case != sandbox.NoUserNamespaces {
		t.Fatalf("a bwrap probe that never finishes should count as no user namespaces: %+v", r)
	}

	writeStub(t, bin, "bwrap", "exit 0")
	start = time.Now()
	r = sandbox.Diagnose(context.Background(), sandbox.Here(t.TempDir()))
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("a hung srt probe held Diagnose for %s (timeout 300ms): %+v", d, r)
	}
	if r.Case != sandbox.SrtFailed {
		t.Fatalf("an srt probe that never finishes should count as srt failing: %+v", r)
	}
}

func TestSrtsProbeRunsInClubsOwnSmallFolderNotWhereverClubWasStarted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("srt is not used on Windows")
	}
	bin := t.TempDir()
	seen := filepath.Join(t.TempDir(), "pwd")
	writeStub(t, bin, "srt", "pwd > "+seen)
	t.Setenv("PATH", bin)
	t.Chdir(t.TempDir())
	clubHome := t.TempDir()
	if err := sandbox.Probe(context.Background(), clubHome, filepath.Join(bin, "srt")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(clubHome, "sandbox"))
	if dir, _ := filepath.EvalSymlinks(string(got[:len(got)-1])); dir != want {
		t.Fatalf("srt's probe ran in %s, want club's own %s (srt scans its working folder, so / or a big home makes setup slow)", dir, want)
	}
}
