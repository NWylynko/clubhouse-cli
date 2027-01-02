package firstrun_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/firstrun"
)

func harnessOnPath(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
}

const loggedOutClaude = `[ "$1 $2" = "auth status" ] && { echo '{"loggedIn": false}'; exit 1; }; exit 1`
const loggedInCodex = `[ "$1 $2" = "login status" ] && { echo "Logged in using ChatGPT"; exit 0; }; exit 1`

func TestDetectPrefersALoggedInHarness(t *testing.T) {
	bin := t.TempDir()
	harnessOnPath(t, bin, "claude", loggedOutClaude)
	harnessOnPath(t, bin, "codex", loggedInCodex)
	t.Setenv("PATH", bin)

	if p := firstrun.Detect(""); p.Setup.Harness != "codex" {
		t.Fatalf("detected setup = %q, want codex (claude is logged out)", p.Setup.Harness)
	}
}
