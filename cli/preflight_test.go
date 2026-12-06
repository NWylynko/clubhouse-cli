package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/firstrun"
)

func fakeHarness(t *testing.T, name, script string) {
	t.Helper()
	dir := os.Getenv("PATH")
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
}

const claudeOut = `[ "$1 $2" = "auth status" ] && { echo '{"loggedIn": false}'; exit 1; }; exit 1`
const claudeIn = `[ "$1 $2" = "auth status" ] && { echo '{"loggedIn": true}'; exit 0; }; exit 1`

func TestPreflightRefusesALoggedOutHarnessBeforeTheSessionStarts(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	fakeHarness(t, "claude", claudeOut)

	var p firstrun.Plan
	p.SetAllAgents(firstrun.Agent{Harness: "claude"})
	err := preflightHarnessLogin(context.Background(), p)
	if err == nil {
		t.Fatal("preflight passed a logged-out claude")
	}
	for _, want := range []string{"claude", "not logged in", "/login"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("preflight error %q does not mention %q", err, want)
		}
	}
}

func TestPreflightPassesALoggedInHarness(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	fakeHarness(t, "claude", claudeIn)
	var p firstrun.Plan
	p.SetAllAgents(firstrun.Agent{Harness: "claude"})
	if err := preflightHarnessLogin(context.Background(), p); err != nil {
		t.Fatalf("preflight refused a logged-in claude: %v", err)
	}
}

func TestPreflightRefusesABriefNobodyLoggedInCanBuild(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	fakeHarness(t, "claude", claudeOut)
	p := firstrun.Plan{Brief: "a static site"}
	err := preflightHarnessLogin(context.Background(), p)
	if err == nil || !strings.Contains(err.Error(), "/login") {
		t.Fatalf("a brief with only a logged-out claude installed started anyway (err = %v)", err)
	}
}

func TestPreflightLetsASessionWithNoHarnessAtAllStart(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := preflightHarnessLogin(context.Background(), firstrun.Plan{Brief: "x"}); err != nil {
		t.Fatalf("no harness installed is the mechanical fleet, not an error: %v", err)
	}
}
