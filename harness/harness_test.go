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
	var sawStdin string
	c.Run = func(_ context.Context, bin string, args []string, _, stdin string) (string, error) {
		if bin != "claude" {
			t.Fatalf("bin=%s", bin)
		}
		saw, sawStdin = args, stdin
		return "ok\n", nil
	}
	out, err := c.Complete(context.Background(), "be careful", "fix this")
	if err != nil || out != "ok" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if sawStdin != "fix this" {
		t.Fatalf("the prompt must go on stdin, got %q", sawStdin)
	}
	joined := strings.Join(saw, " ")
	for _, want := range []string{"-p", "--tools  --disallowedTools mcp__* --strict-mcp-config --setting-sources  --output-format text",
		"--system-prompt be careful", "--model opus"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args missing %q: %v", want, saw)
		}
	}
	if strings.Contains(joined, "fix this") || strings.Contains(joined, "dangerously") {
		t.Fatalf("no prompt in argv and no bypass flag: %v", saw)
	}
}

func TestAgentArgvPerHarnessRunsInTheGivenDirectory(t *testing.T) {
	cases := map[harness.Name][]string{
		harness.Claude: {"-p", "--tools Bash", "--permission-mode bypassPermissions", "--settings", "scaffold it"},
		harness.Codex:  {"exec", `-c default_permissions="club_setup"`, `-c permissions.club_setup.extends=":workspace"`, "-c permissions.club_setup.network.enabled=true", `/.ssh"="deny"`, `approval_policy="never"`, "scaffold it"},
		harness.Grok:   {"--output-format stream-json", "--always-approve", "--no-auto-update", "--sandbox club-setup", "-p scaffold it"},
	}
	for name, want := range cases {
		t.Run(string(name), func(t *testing.T) {
			defer harness.StubVersion("2.1.352")()
			defer harness.StubCodexSandbox("")()
			defer harness.StubHostSandbox("", "")()
			c := &harness.Client{Name: name, Bin: string(name)}
			var sawArgs []string
			var sawDir string
			c.RunAgent = func(_ context.Context, bin string, args []string, dir string, _ io.Writer) error {
				sawArgs, sawDir = args, dir
				return nil
			}
			here := t.TempDir()
			if err := c.Agent(context.Background(), here, "scaffold it", io.Discard); err != nil {
				t.Fatal(err)
			}
			if sawDir != here {
				t.Fatalf("ran in %q, want the directory it was given", sawDir)
			}
			joined := strings.Join(sawArgs, " ")
			for _, w := range want {
				if !strings.Contains(joined, w) {
					t.Fatalf("%s agent args missing %q: %v", name, w, sawArgs)
				}
			}
			if strings.Contains(joined, "dangerously") || (name == harness.Codex && strings.Contains(joined, "--sandbox")) {
				t.Fatalf("%s agent: no bypass, and no --sandbox for Codex since it overrides the profile: %v", name, sawArgs)
			}
			if strings.Contains(joined, "--mode ask") {
				t.Fatalf("%s agent must not run in read-only ask mode: %v", name, sawArgs)
			}
		})
	}
}

func TestCompleteRunsInAnEmptyFolder(t *testing.T) {
	c := &harness.Client{Name: harness.Grok, Bin: "grok"}
	var sawDir string
	var entries []os.DirEntry
	c.Run = func(_ context.Context, _ string, _ []string, dir, _ string) (string, error) {
		sawDir = dir
		entries, _ = os.ReadDir(dir)
		return "ok", nil
	}
	if _, err := c.Complete(context.Background(), "sys", "resolve this"); err != nil {
		t.Fatal(err)
	}
	if sawDir == "" || len(entries) != 0 {
		t.Fatalf("Complete ran in %q holding %v, want an empty folder", sawDir, entries)
	}
	if _, err := os.Stat(sawDir); !os.IsNotExist(err) {
		t.Fatalf("the empty folder was left behind: %v", err)
	}
}

func TestReadOnlyTextTurnsForCodexAndGrok(t *testing.T) {
	defer harness.StubHostSandbox("", "")()
	for name, want := range map[harness.Name][]string{
		harness.Codex: {"exec --sandbox read-only", "-"},
		harness.Grok:  {"--sandbox read-only", "--tools ", "--disable-web-search"},
	} {
		c := &harness.Client{Name: name, Bin: string(name)}
		var saw []string
		c.Run = func(_ context.Context, _ string, args []string, _, _ string) (string, error) {
			saw = args
			return "ok", nil
		}
		if _, err := c.Complete(context.Background(), "sys", "user"); err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(saw, " ")
		for _, w := range want {
			if !strings.Contains(joined, w) {
				t.Fatalf("%s text turn misses %q: %v", name, w, saw)
			}
		}
	}
}

func TestAGrokTextTurnReadsItsPromptFromAFile(t *testing.T) {
	c := &harness.Client{Name: harness.Grok, Bin: "grok"}
	long := strings.Repeat("x", 200<<10)
	var got string
	c.Run = func(_ context.Context, _ string, args []string, _, stdin string) (string, error) {
		for i, a := range args {
			if a == "--prompt-file" {
				b, err := os.ReadFile(args[i+1])
				if err != nil {
					t.Fatal(err)
				}
				got = string(b)
			}
			if a == "-p" || strings.Contains(a, "xxxx") {
				t.Fatalf("the prompt must not be an argument: %.80q", a)
			}
		}
		if stdin != "" {
			t.Fatal("grok reads its prompt from the file, not stdin")
		}
		return "ok", nil
	}
	if _, err := c.Complete(context.Background(), "sys", long); err != nil {
		t.Fatal(err)
	}
	if got != "sys\n\n"+long {
		t.Fatalf("the prompt file held %d bytes", len(got))
	}
}

func TestAWarningOnStderrIsNotPartOfTheAnswer(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\ncat >/dev/null\necho 'your sign-in expires soon' >&2\necho resolved\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := (&harness.Client{Name: harness.Claude, Bin: bin}).Complete(context.Background(), "sys", "user")
	if err != nil || out != "resolved" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestAgentEnvDropsSecretsAndOtherAgentsKeys(t *testing.T) {
	env := []string{"PATH=/bin", "HOME=/h", "CLUB_MEMBER_SECRET=s", "GH_TOKEN=t", "SSH_AUTH_SOCK=/sock",
		"AWS_SECRET_ACCESS_KEY=a", "ANTHROPIC_API_KEY=k", "OPENAI_API_KEY=o", "XAI_API_KEY=x"}
	got := strings.Join(harness.AgentEnv(harness.Claude, env), " ")
	if got != "PATH=/bin HOME=/h ANTHROPIC_API_KEY=k" {
		t.Fatalf("claude env: %s", got)
	}
	if got := strings.Join(harness.AgentEnv(harness.Codex, env), " "); got != "PATH=/bin HOME=/h OPENAI_API_KEY=o" {
		t.Fatalf("codex env: %s", got)
	}
	grok := strings.Join(harness.AgentEnv(harness.Grok, append(env, "GROK_CLAUDE_HOOKS_ENABLED=1")), " ")
	if grok != "PATH=/bin HOME=/h XAI_API_KEY=x GROK_CLAUDE_HOOKS_ENABLED=0 GROK_CURSOR_HOOKS_ENABLED=0" {
		t.Fatalf("grok env: %s", grok)
	}
}

func TestGrokTextTurnCarriesItsInstructionsInThePrompt(t *testing.T) {
	c := &harness.Client{Name: harness.Grok, Bin: "grok", Model: "grok-4.7"}
	var saw []string
	var prompt []byte
	c.Run = func(_ context.Context, _ string, args []string, _, _ string) (string, error) {
		saw = args
		prompt, _ = os.ReadFile(args[len(args)-1])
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
	if !strings.Contains(string(prompt), "resolve conflicts, keep both sides") || !strings.Contains(string(prompt), "the hunk") {
		t.Fatalf("the prompt must carry the instructions and the question together: %q", prompt)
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
