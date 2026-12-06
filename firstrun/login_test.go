package firstrun_test

import (
	"os"
	"path/filepath"
	"strings"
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

func TestThePickerMarksALoggedOutHarnessAndWillNotPickIt(t *testing.T) {
	bin := t.TempDir()
	harnessOnPath(t, bin, "claude", loggedOutClaude)
	harnessOnPath(t, bin, "codex", loggedInCodex)
	t.Setenv("PATH", bin)
	t.Setenv("CLUB_HOME", t.TempDir())

	var out strings.Builder
	asked := map[string]bool{firstrun.QBox: true, firstrun.QMirror: true, firstrun.QStarter: true, firstrun.QBrief: true}
	p, err := firstrun.Ask(strings.NewReader("y\nclaude\ncodex\n\n"), &out, firstrun.Plan{}, asked, firstrun.Remembered{})
	if err != nil {
		t.Fatal(err)
	}
	o := out.String()
	if strings.Contains(o, "claude ✓") {
		t.Fatalf("the picker shows a logged-out claude as ✓:\n%s", o)
	}
	if !strings.Contains(o, "not logged in") || !strings.Contains(o, "/login") {
		t.Fatalf("the picker does not say claude is logged out and how to fix it:\n%s", o)
	}
	if p.Setup.Harness != "codex" {
		t.Fatalf("setup = %q, want codex — the logged-out claude must not be pickable", p.Setup.Harness)
	}
}

func TestDetectPrefersALoggedInHarness(t *testing.T) {
	bin := t.TempDir()
	harnessOnPath(t, bin, "claude", loggedOutClaude)
	harnessOnPath(t, bin, "codex", loggedInCodex)
	t.Setenv("PATH", bin)

	if p := firstrun.Detect(""); p.Setup.Harness != "codex" {
		t.Fatalf("detected setup = %q, want codex (claude is logged out)", p.Setup.Harness)
	}
}
