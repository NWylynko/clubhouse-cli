package harness_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func TestFakeComplete(t *testing.T) {
	c := harness.Fake(func(_ context.Context, system, user string) (string, error) {
		if !strings.Contains(system, "merger") && system != "sys" {
			t.Fatalf("system=%q", system)
		}
		return "resolved:" + user, nil
	})
	out, err := c.Complete(context.Background(), "sys", "body")
	if err != nil || out != "resolved:body" {
		t.Fatalf("got %q err=%v", out, err)
	}
}

func TestClaudeArgs(t *testing.T) {
	c := &harness.Client{Name: harness.Claude, Model: "opus", Bin: "claude"}
	var saw []string
	c.Run = func(_ context.Context, bin string, args []string, _, stdin string) (string, error) {
		if bin != "claude" {
			t.Fatalf("bin=%s", bin)
		}
		if stdin != "" {
			t.Fatal("claude should pass prompt as argv, not stdin")
		}
		saw = args
		return "ok\n", nil
	}
	out, err := c.Complete(context.Background(), "be careful", "fix this")
	if err != nil || out != "ok" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	joined := strings.Join(saw, " ")
	for _, want := range []string{"-p", "--system-prompt", "be careful", "--model", "opus", "fix this"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args missing %q: %v", want, saw)
		}
	}
}

func TestAgentArgvPerHarnessRunsInTheGivenDirectory(t *testing.T) {
	cases := map[harness.Name][]string{
		harness.Claude: {"-p", "--dangerously-skip-permissions", "scaffold it"},
		harness.Codex:  {"exec", "--sandbox", "workspace-write", `approval_policy="never"`, "scaffold it"},
		harness.Grok:   {"--output-format stream-json", "--always-approve", "--no-auto-update", "-p scaffold it"},
	}
	for name, want := range cases {
		t.Run(string(name), func(t *testing.T) {
			c := &harness.Client{Name: name, Bin: string(name)}
			var sawArgs []string
			var sawDir string
			c.RunAgent = func(_ context.Context, bin string, args []string, dir string, _ io.Writer) error {
				sawArgs, sawDir = args, dir
				return nil
			}
			if err := c.Agent(context.Background(), "/tmp/scaffold-here", "scaffold it", io.Discard); err != nil {
				t.Fatal(err)
			}
			if sawDir != "/tmp/scaffold-here" {
				t.Fatalf("ran in %q, want the directory it was given", sawDir)
			}
			joined := strings.Join(sawArgs, " ")
			for _, w := range want {
				if !strings.Contains(joined, w) {
					t.Fatalf("%s agent args missing %q: %v", name, w, sawArgs)
				}
			}
			if strings.Contains(joined, "--mode ask") {
				t.Fatalf("%s agent must not run in read-only ask mode: %v", name, sawArgs)
			}
		})
	}
}

func TestCompleteRunsInTheGivenDirectory(t *testing.T) {
	c := &harness.Client{Name: harness.Grok, Bin: "grok", Dir: "/tmp/session-work"}
	var sawDir string
	c.Run = func(_ context.Context, _ string, _ []string, dir, _ string) (string, error) {
		sawDir = dir
		return "ok", nil
	}
	if _, err := c.Complete(context.Background(), "sys", "resolve this"); err != nil {
		t.Fatal(err)
	}
	if sawDir != "/tmp/session-work" {
		t.Fatalf("Complete ran in %q, want the session work tree", sawDir)
	}
}

func TestGrokTextTurnCarriesItsInstructionsInThePrompt(t *testing.T) {
	c := &harness.Client{Name: harness.Grok, Bin: "grok", Model: "grok-4.7"}
	var saw []string
	c.Run = func(_ context.Context, _ string, args []string, _, _ string) (string, error) {
		saw = args
		return "ok", nil
	}
	if _, err := c.Complete(context.Background(), "resolve conflicts, keep both sides", "the hunk"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(saw, " ")
	if !strings.Contains(joined, "--always-approve") {
		t.Fatalf("a grok text turn can block on an approval prompt nothing will answer: %v", saw)
	}
	if strings.Contains(joined, "--system-prompt") {
		t.Fatalf("grok ignores a replaced system prompt on its own models, so the instructions would be lost: %v", saw)
	}
	if len(saw) < 2 || saw[len(saw)-2] != "-p" || !strings.Contains(saw[len(saw)-1], "resolve conflicts, keep both sides") ||
		!strings.Contains(saw[len(saw)-1], "the hunk") {
		t.Fatalf("the prompt must carry the instructions and the question together: %v", saw)
	}
	if !strings.Contains(joined, "--model grok-4.7") || !strings.Contains(joined, "--output-format plain") {
		t.Fatalf("model or output format missing: %v", saw)
	}
}

func TestAvailableListsOnlyInstalledHarnesses(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "codex")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	got := map[harness.Name]bool{}
	for _, a := range harness.Available() {
		got[a.Name] = a.Present
		if a.Present && a.Bin == "" {
			t.Fatalf("%s reported present with no binary path", a.Name)
		}
	}
	if !got[harness.Codex] {
		t.Fatalf("codex is on PATH but was not reported present: %+v", harness.Available())
	}
	if got[harness.Claude] || got[harness.Grok] {
		t.Fatalf("reported an uninstalled harness as present: %+v", harness.Available())
	}
}

func TestSuggestedModelsAreHintsForEveryKnownHarness(t *testing.T) {
	for _, n := range []harness.Name{harness.Claude, harness.Codex, harness.Grok} {
		if len(harness.SuggestedModels(n)) == 0 {
			t.Errorf("no model hints for %s", n)
		}
	}
	if got := harness.SuggestedModels("nope"); got != nil {
		t.Errorf("unknown harness should have no hints, got %v", got)
	}
}

func TestLookupUnknownReturnsNil(t *testing.T) {
	if c := harness.Lookup("not-a-real-harness-xyz", ""); c != nil {
		t.Fatalf("want nil, got %+v", c)
	}
}

func TestWrapRewritesTheCommandOfEveryTurn(t *testing.T) {
	wrap := func(bin string, args []string, dir string) (string, []string) {
		return "/opt/srt", append([]string{"--in", dir, "--", bin}, args...)
	}
	c := &harness.Client{Name: harness.Claude, Bin: "/bin/claude", Dir: "/work/merge", Wrap: wrap}
	var sawBin string
	var sawArgs []string
	c.Run = func(_ context.Context, bin string, args []string, dir, _ string) (string, error) {
		sawBin, sawArgs = bin, args
		if dir != "/work/merge" {
			t.Fatalf("ran in %q", dir)
		}
		return "ok", nil
	}
	if _, err := c.Complete(context.Background(), "sys", "user"); err != nil {
		t.Fatal(err)
	}
	if sawBin != "/opt/srt" || strings.Join(sawArgs[:4], " ") != "--in /work/merge -- /bin/claude" || sawArgs[4] != "-p" {
		t.Fatalf("Complete ran %s %v", sawBin, sawArgs)
	}

	c.RunAgent = func(_ context.Context, bin string, args []string, dir string, _ io.Writer) error {
		sawBin, sawArgs = bin, args
		return nil
	}
	if err := c.Agent(context.Background(), "/work/setup", "scaffold", io.Discard); err != nil {
		t.Fatal(err)
	}
	if sawBin != "/opt/srt" || strings.Join(sawArgs[:4], " ") != "--in /work/setup -- /bin/claude" {
		t.Fatalf("Agent ran %s %v", sawBin, sawArgs)
	}
}
