package git_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/git"
)

func TestBundledGitRefusesTheExtTransportAndRunsNothing(t *testing.T) {
	requireBin(t)
	dir := t.TempDir()
	marker := filepath.Join(dir, "pwned")

	err := git.Run(context.Background(), "", "clone",
		"ext::sh -c 'touch "+marker+"'", filepath.Join(dir, "clone"))
	if err == nil {
		t.Fatal("a clone of an ext:: URL succeeded — git's default transport policy " +
			"no longer refuses ext, and every wire-supplied git URL is now an RCE sink")
	}
	if !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("the ext:: clone failed for the wrong reason (%v) — this test only "+
			"proves anything if the TRANSPORT was refused", err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("the ext:: command executed despite the clone failing — the refusal " +
			"came too late to prevent execution")
	}
}

func TestFileTransportStaysGatedAtUserPolicy(t *testing.T) {
	requireBin(t)
	bin, err := git.Bin()
	if err != nil {
		t.Skipf("bundled git unavailable: %v", err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := git.Run(context.Background(), "", "init", "-q", src); err != nil {
		t.Fatal(err)
	}
	if err := git.Run(context.Background(), src, "commit", "-q", "--allow-empty", "-m", "x"); err != nil {
		t.Fatal(err)
	}

	clone := exec.Command(bin, "clone", "-q", "file://"+src, filepath.Join(dir, "dst"))
	clone.Env = append(git.Env(), "GIT_PROTOCOL_FROM_USER=0")
	out, err := clone.CombinedOutput()
	if err == nil {
		t.Fatalf("a not-from-user file:// clone was allowed — `file` has been promoted "+
			"out of git's `user` policy (an allowlist in git.Env() does exactly this), "+
			"so a redirect or submodule URL can now reach the local filesystem: %s", out)
	}
	if !strings.Contains(string(out), "not allowed") {
		t.Fatalf("the not-from-user file:// clone failed for the wrong reason: %v %s", err, out)
	}

	ok := exec.Command(bin, "clone", "-q", "file://"+src, filepath.Join(dir, "dst2"))
	ok.Env = git.Env()
	if out, err := ok.CombinedOutput(); err != nil {
		t.Fatalf("a from-user file:// clone was refused, which club needs for "+
			"same-machine cutover and migrate: %v %s", err, out)
	}
}
