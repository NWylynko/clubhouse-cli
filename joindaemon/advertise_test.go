package joindaemon_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/joindaemon"
)

func onlyHarnesses(t *testing.T, scripts map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
}

const claudeLoggedOutScript = `if [ "$1 $2" = "auth status" ]; then echo '{"loggedIn": false}'; exit 1; fi
exit 1
`

const claudeLoggedInScript = `if [ "$1 $2" = "auth status" ]; then echo '{"loggedIn": true}'; exit 0; fi
exit 0
`

func TestAMemberWithALoggedOutHarnessAdvertisesNone(t *testing.T) {
	for _, env := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX"} {
		t.Setenv(env, "")
		os.Unsetenv(env)
	}
	onlyHarnesses(t, map[string]string{"claude": claudeLoggedOutScript})
	if got := joindaemon.UsableHarness(context.Background()); got != "" {
		t.Fatalf("an installed but logged-out claude was advertised as %q — that member would take the conductor and fail", got)
	}

	onlyHarnesses(t, map[string]string{"claude": claudeLoggedInScript})
	if got := joindaemon.UsableHarness(context.Background()); got != "claude" {
		t.Fatalf("a logged-in claude should be advertised, got %q", got)
	}

	onlyHarnesses(t, map[string]string{})
	if got := joindaemon.UsableHarness(context.Background()); got != "" {
		t.Fatalf("no harness installed, got %q", got)
	}
}
