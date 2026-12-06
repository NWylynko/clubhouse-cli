package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentExtractsNeverTearDownAGitThatIsAlreadyInUse(t *testing.T) {
	if len(embeddedArchive) == 0 {
		t.Skip("no bundled git for this platform")
	}
	src := t.TempDir()
	setup := filepath.Join(t.TempDir(), "git", "setup")
	if err := ExtractArchive(embeddedArchive, setup); err != nil {
		t.Fatal(err)
	}
	run := func(bin, dir string, args ...string) (string, error) {
		c := exec.CommandContext(context.Background(), bin, args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+src,
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := c.CombinedOutput()
		return string(out), err
	}
	if out, err := run(findLauncher(setup), src, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err, out)
	}
	if out, err := run(findLauncher(setup), src, "commit", "-q", "--allow-empty", "-m", "x"); err != nil {
		t.Fatal(err, out)
	}

	var failures, clones atomic.Int64
	var firstErr atomic.Value
	for round := range 2 {
		prefix := filepath.Join(t.TempDir(), "git", "v")
		stop := make(chan struct{})
		var users sync.WaitGroup
		for range 4 {
			users.Add(1)
			go func() {
				defer users.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					if _, err := os.Stat(filepath.Join(prefix, ".clubhouse-git-ok")); err != nil {
						continue
					}
					bin := findLauncher(prefix)
					if bin == "" {
						failures.Add(1)
						firstErr.CompareAndSwap(nil, "marker present but no launcher")
						continue
					}
					clones.Add(1)
					if out, err := run(bin, "", "clone", "-q", src, filepath.Join(t.TempDir(), "c")); err != nil {
						failures.Add(1)
						firstErr.CompareAndSwap(nil, out)
					}
				}
			}()
		}
		var extractors sync.WaitGroup
		for i := range 3 {
			extractors.Add(1)
			go func() {
				defer extractors.Done()
				time.Sleep(time.Duration(i) * 150 * time.Millisecond)
				if err := ExtractArchive(embeddedArchive, prefix); err != nil {
					t.Errorf("round %d extractor %d: %v", round, i, err)
				}
			}()
		}
		extractors.Wait()
		time.Sleep(200 * time.Millisecond)
		close(stop)
		users.Wait()
	}
	if clones.Load() == 0 {
		t.Fatal("no clone ever ran against an installed git — the race was never exercised")
	}
	if n := failures.Load(); n > 0 {
		t.Fatalf("%d of %d git runs failed while a second process finished extracting into the same prefix — an install in use must never be torn down. first: %v", n, clones.Load(), firstErr.Load())
	}
}

func TestALauncherWithoutTheCompletionMarkerIsNotTrusted(t *testing.T) {
	if len(embeddedArchive) == 0 {
		t.Skip("no bundled git for this platform")
	}
	t.Setenv("CLUB_HOME", t.TempDir())
	ResetResolveForTest()
	t.Cleanup(ResetResolveForTest)
	prefix, err := Prefix()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(prefix, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prefix, "cmd", "git"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin, err := Bin()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "--version").CombinedOutput(); err != nil {
		t.Fatalf("Bin() trusted a half-extracted install (launcher present, no completion marker): %v %s", err, out)
	}
}
