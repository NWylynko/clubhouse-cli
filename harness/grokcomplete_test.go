package harness_test

import (
	"context"
	"slices"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func grokCompleteArgv(t *testing.T) []string {
	t.Helper()
	c := &harness.Client{Name: harness.Grok, Bin: "grok", Model: "grok-4.7"}
	var saw []string
	c.Run = func(_ context.Context, _ string, args []string, _, _ string) (string, error) {
		saw = slices.Clone(args)
		return "ok", nil
	}
	if _, err := c.Complete(context.Background(), "sys", "user"); err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(saw, "--prompt-file"); i >= 0 && i+1 < len(saw) {
		saw[i+1] = "PROMPT"
	}
	return saw
}

var grokSandboxedText = []string{"--no-auto-update", "--output-format", "plain", "--always-approve", "--sandbox", "read-only",
	"--tools", "", "--disable-web-search", "--no-subagents", "--no-memory", "--model", "grok-4.7", "--prompt-file", "PROMPT"}

var grokUnsandboxedText = []string{"--no-auto-update", "--output-format", "plain", "--always-approve",
	"--tools", "", "--disable-web-search", "--no-subagents", "--no-memory", "--model", "grok-4.7", "--prompt-file", "PROMPT"}

func TestGrokTextTurnOnMacKeepsItsReadOnlySandbox(t *testing.T) {
	defer harness.StubGOOS("darwin")()
	onlyPath(t)
	if got := grokCompleteArgv(t); !slices.Equal(got, grokSandboxedText) {
		t.Fatalf("macOS argv changed:\n got %q\nwant %q", got, grokSandboxedText)
	}
}

func TestGrokTextTurnOnLinuxUsesTheSandboxWhenItCanStart(t *testing.T) {
	defer harness.StubGOOS("linux")()
	dir := onlyPath(t)
	fakeBin(t, dir, "bwrap", "exit 0")
	if got := grokCompleteArgv(t); !slices.Equal(got, grokSandboxedText) {
		t.Fatalf("got %q\nwant %q", got, grokSandboxedText)
	}
}

func TestGrokTextTurnOnLinuxLeavesTheSandboxOutWithoutBubblewrap(t *testing.T) {
	defer harness.StubGOOS("linux")()
	onlyPath(t)
	if got := grokCompleteArgv(t); !slices.Equal(got, grokUnsandboxedText) {
		t.Fatalf("grok refuses to start with --sandbox and no bwrap:\n got %q\nwant %q", got, grokUnsandboxedText)
	}
}

func TestGrokTextTurnOnLinuxLeavesTheSandboxOutWhenUserNamespacesAreBlocked(t *testing.T) {
	defer harness.StubGOOS("linux")()
	dir := onlyPath(t)
	fakeBin(t, dir, "bwrap", `echo "bwrap: setting up uid map: Permission denied" >&2; exit 1`)
	if got := grokCompleteArgv(t); !slices.Equal(got, grokUnsandboxedText) {
		t.Fatalf("got %q\nwant %q", got, grokUnsandboxedText)
	}
	if c := calls(t, dir, "bwrap"); len(c) != 1 {
		t.Fatalf("decided by one probe before the run, not by retrying: %v", c)
	}
}
