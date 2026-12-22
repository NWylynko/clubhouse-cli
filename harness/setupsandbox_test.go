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
		{harness.Claude, "2.1.352", "linux", found, "runs in Claude Code's own sandbox"},
		{harness.Claude, "2.1.352", "darwin", missing, "runs in Claude Code's own sandbox"},
		{harness.Claude, "2.1.352", "linux", missing, "install them"},
		{harness.Claude, "2.1.300", "darwin", found, "`claude update`"},
		{harness.Codex, "", "linux", found, "Codex's own sandbox"},
		{harness.Grok, "", "linux", found, "Grok's own sandbox"},
	}
	for _, c := range cases {
		restore := harness.StubVersion(c.version)
		got := harness.SetupSandbox(ctx, c.name, c.goos, c.look)
		restore()
		if !strings.Contains(got, c.want) {
			t.Errorf("%s %s on %s: %q, want %q", c.name, c.version, c.goos, got, c.want)
		}
	}
}
