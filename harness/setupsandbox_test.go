package harness_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func TestDoctorSaysHowTheSetupAgentIsSandboxed(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"claude", "codex", "grok"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	ctx := context.Background()
	found := func(string) (string, error) { return "/usr/bin/x", nil }
	missing := func(string) (string, error) { return "", errors.New("not found") }

	cases := []struct {
		name    harness.Name
		version string
		goos    string
		look    func(string) (string, error)
		want    string
	}{
		{harness.Claude, "2.1.352", "linux", found, "setup, merge and fix agents run in Claude Code's own sandbox"},
		{harness.Claude, "2.1.352", "darwin", missing, "setup, merge and fix agents run in Claude Code's own sandbox"},
		{harness.Claude, "2.1.352", "linux", missing, "install them"},
		{harness.Claude, "2.1.300", "darwin", found, "`claude update`\nthe merge and fix agents work text-only"},
		{harness.Codex, "", "linux", found, "Codex's own sandbox"},
		{harness.Codex, "0.130.0", "darwin", found, "For your security, update it: `codex update`"},
		{harness.Grok, "", "linux", found, "Grok's own sandbox"},
	}
	defer harness.StubCodexSandbox("")()
	defer harness.StubUserNamespace("")()
	for _, c := range cases {
		restore := harness.StubVersion(c.version)
		got := harness.SetupSandbox(ctx, c.name, c.goos, c.look)
		restore()
		if !strings.Contains(got, c.want) {
			t.Errorf("%s %s on %s: %q, want %q", c.name, c.version, c.goos, got, c.want)
		}
	}
}

func TestDoctorSaysWhenCodexsSandboxCannotStart(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	defer harness.StubVersion("0.179.0")()
	defer harness.StubCodexSandbox("bwrap: No permissions to create a new namespace")()
	got := harness.SetupSandbox(context.Background(), harness.Codex, "linux", nil)
	if !strings.Contains(got, "without a sandbox") || !strings.Contains(got, "bwrap: No permissions") {
		t.Fatalf("doctor = %q", got)
	}
}

func TestDoctorSaysWhenBubblewrapCannotMakeANamespace(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"claude", "grok"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	defer harness.StubVersion("2.1.352")()
	defer harness.StubUserNamespace("bwrap: No permissions to create a new namespace")()
	found := func(string) (string, error) { return "/usr/bin/x", nil }
	for _, n := range []harness.Name{harness.Claude, harness.Grok} {
		got := harness.SetupSandbox(context.Background(), n, "linux", found)
		if !strings.Contains(got, "without a sandbox") || !strings.Contains(got, "user namespace") ||
			!strings.Contains(got, "fix: allow unprivileged user namespaces") {
			t.Errorf("%s doctor = %q", n, got)
		}
	}
	if got := harness.SetupSandbox(context.Background(), harness.Claude, "darwin", found); !strings.Contains(got, "own sandbox") {
		t.Errorf("macOS needs no namespace check: %q", got)
	}
}
