package harness_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func codexSetup(t *testing.T, version, sandboxWhy string) (args []string, notices []string) {
	t.Helper()
	defer harness.StubVersion(version)()
	defer harness.StubCodexSandbox(sandboxWhy)()
	c := &harness.Client{Name: harness.Codex, Bin: "codex", Notice: func(m string) { notices = append(notices, m) }}
	c.RunAgent = func(_ context.Context, _ string, a []string, _ string, _ io.Writer) error {
		args = a
		return nil
	}
	if err := c.Agent(context.Background(), t.TempDir(), "scaffold it", io.Discard); err != nil {
		t.Fatal(err)
	}
	return args, notices
}

func TestCodexSetupUsesTheProfileWhenItsSandboxStarts(t *testing.T) {
	args, notices := codexSetup(t, "0.179.0", "")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, `default_permissions="club_setup"`) || strings.Contains(joined, "dangerously") {
		t.Fatalf("args = %v", args)
	}
	if len(notices) != 0 {
		t.Fatalf("no notice expected, got %v", notices)
	}
}

func TestAnOldCodexRunsSetupWithTodaysFlagsAndSaysToUpdate(t *testing.T) {
	args, notices := codexSetup(t, "0.138.0", "")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--sandbox workspace-write") || !strings.Contains(joined, "network_access=true") ||
		strings.Contains(joined, "default_permissions") || strings.Contains(joined, "dangerously") {
		t.Fatalf("args = %v", args)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "For your security, update it: `codex update`") {
		t.Fatalf("notices = %v", notices)
	}
}

func TestCodexSetupRunsWithoutASandboxWhenThePreCheckFailsAndSaysWhy(t *testing.T) {
	args, notices := codexSetup(t, "0.179.0", "bwrap: No permissions to create a new namespace")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--dangerously-bypass-approvals-and-sandbox") || strings.Contains(joined, "default_permissions") {
		t.Fatalf("args = %v", args)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "runs without a sandbox") ||
		!strings.Contains(notices[0], "bwrap: No permissions to create a new namespace") {
		t.Fatalf("notices = %v", notices)
	}
}

func TestCodexSandboxReasonPicksTheBwrapLine(t *testing.T) {
	out := "WARNING: failed to clean up stale arg0 temp dirs\nbwrap: No permissions to create a new namespace, likely because...\n"
	if got := harness.CodexSandboxReason(out, nil); !strings.HasPrefix(got, "bwrap: No permissions") {
		t.Fatalf("reason = %q", got)
	}
}

func TestEveryCodexRunTurnsOffTheMembersHooks(t *testing.T) {
	runs := map[string][]string{}
	runs["setup"], _ = codexSetup(t, "0.179.0", "")
	runs["setup, old codex"], _ = codexSetup(t, "0.100.0", "")
	runs["setup, no sandbox"], _ = codexSetup(t, "0.179.0", "bwrap: No permissions to create a new namespace")
	c := &harness.Client{Name: harness.Codex, Bin: "codex"}
	c.Run = func(_ context.Context, _ string, a []string, _, _ string) (string, error) {
		runs["merge and fix"] = a
		return "ok", nil
	}
	if _, err := c.Complete(context.Background(), "sys", "body"); err != nil {
		t.Fatal(err)
	}
	for name, args := range runs {
		if !strings.Contains(strings.Join(args, " "), "-c features.hooks=false") {
			t.Fatalf("%s: codex would run the member's hooks: %v", name, args)
		}
	}
}
