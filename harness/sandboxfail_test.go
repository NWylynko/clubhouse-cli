package harness_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

// setupRuns runs one setup with a stand-in agent. Each run writes the next
// output from outs and returns the matching error.
func setupRuns(t *testing.T, name harness.Name, outs []string, errs []error) (runs [][]string, notices []string, err error) {
	t.Helper()
	onlyPath(t) // a failed run asks the agent on PATH if it is logged in
	defer harness.StubVersion("2.1.352")()
	defer harness.StubHostSandbox("", "")()
	c := &harness.Client{Name: name, Bin: string(name), Notice: func(m string) { notices = append(notices, m) }}
	c.RunAgent = func(_ context.Context, _ string, args []string, _ string, out io.Writer) error {
		i := len(runs)
		runs = append(runs, args)
		if i < len(outs) {
			_, _ = io.WriteString(out, outs[i])
		}
		if i < len(errs) {
			return errs[i]
		}
		return nil
	}
	err = c.Agent(context.Background(), t.TempDir(), "scaffold it", io.Discard)
	return runs, notices, err
}

const (
	claudeTurn    = `{"type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}` + "\n"
	claudeStartup = "Error: sandbox required but unavailable: bubblewrap (bwrap) not installed\n"
	grokTurn      = `{"type":"assistant","text":"working"}` + "\n"
	grokStartup   = "error: this sandbox could not enforce its deny list on Linux: bwrap exec failed\n"
)

var errExit1 = errors.New("exit status 1")

func toolResult(text string, isError bool) string {
	e := "false"
	if isError {
		e = "true"
	}
	return `{"type":"user","message":{"content":[{"type":"tool_result","is_error":` + e + `,"content":"` + text + `"}]}}` + "\n"
}

func TestASuccessfulSetupThatPrintsTheFailurePhrasesIsNotRerun(t *testing.T) {
	out := claudeTurn + toolResult("Sandbox is required but failed to initialize: from a README", false) +
		"Error: sandbox required but unavailable: printed by a script\n" + claudeTurn
	runs, notices, err := setupRuns(t, harness.Claude, []string{out}, nil)
	if err != nil || len(runs) != 1 || len(notices) != 0 {
		t.Fatalf("err=%v runs=%d notices=%v", err, len(runs), notices)
	}

	runs, notices, err = setupRuns(t, harness.Grok, []string{grokTurn + grokStartup + "bwrap: printed by a script\n"}, nil)
	if err != nil || len(runs) != 1 || len(notices) != 0 {
		t.Fatalf("grok: err=%v runs=%d notices=%v", err, len(runs), notices)
	}
}

func TestASetupThatFailsMidwayIsNotRerunWithoutTheSandbox(t *testing.T) {
	runs, notices, err := setupRuns(t, harness.Claude, []string{claudeTurn + claudeStartup}, []error{errExit1})
	if err == nil || len(runs) != 1 || len(notices) != 0 {
		t.Fatalf("claude: err=%v runs=%d notices=%v", err, len(runs), notices)
	}
	runs, notices, err = setupRuns(t, harness.Grok, []string{grokTurn + grokStartup}, []error{errExit1})
	if err == nil || len(runs) != 1 || len(notices) != 0 {
		t.Fatalf("grok: err=%v runs=%d notices=%v", err, len(runs), notices)
	}
}

func TestASandboxThatBreaksMidwayFailsSetupWithAPlainMessage(t *testing.T) {
	out := claudeTurn + toolResult("Sandbox is required but failed to initialize: bwrap: setting up uid map: Permission denied", true) + claudeTurn
	runs, notices, err := setupRuns(t, harness.Claude, []string{out}, nil)
	if len(runs) != 1 || len(notices) != 0 {
		t.Fatalf("no rerun and no notice: runs=%d notices=%v", len(runs), notices)
	}
	if err == nil || !strings.Contains(err.Error(), "stopped working partway through setup") ||
		!strings.Contains(err.Error(), "setting up uid map") || !strings.Contains(err.Error(), "club doctor") {
		t.Fatalf("err = %v", err)
	}
}

func TestAnAgentThatStopsAtStartupRunsSetupWithoutTheSandboxAndSaysWhy(t *testing.T) {
	runs, notices, err := setupRuns(t, harness.Claude, []string{claudeStartup}, []error{errExit1})
	if err != nil || len(runs) != 2 || !slices.Contains(runs[1], "--dangerously-skip-permissions") {
		t.Fatalf("claude: err=%v runs=%v", err, runs)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "bubblewrap (bwrap) not installed") {
		t.Fatalf("claude notices = %v", notices)
	}
	runs, notices, err = setupRuns(t, harness.Grok, []string{grokStartup}, []error{errExit1})
	if err != nil || len(runs) != 2 || slices.Contains(runs[1], "--sandbox") {
		t.Fatalf("grok: err=%v runs=%v", err, runs)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "could not enforce its deny list") {
		t.Fatalf("grok notices = %v", notices)
	}
}

func TestTheUpFrontCheckDecidesBeforeTheAgentRuns(t *testing.T) {
	for _, n := range []harness.Name{harness.Claude, harness.Grok} {
		defer harness.StubVersion("2.1.352")()
		var notices []string
		var runs [][]string
		restore := harness.StubHostSandbox("bubblewrap can't create a user namespace here (no permission)", "allow unprivileged user namespaces on this machine")
		c := &harness.Client{Name: n, Bin: string(n), Notice: func(m string) { notices = append(notices, m) }}
		c.RunAgent = func(_ context.Context, _ string, args []string, _ string, _ io.Writer) error {
			runs = append(runs, args)
			return nil
		}
		err := c.Agent(context.Background(), t.TempDir(), "scaffold it", io.Discard)
		restore()
		joined := strings.Join(runs[0], " ")
		if err != nil || len(runs) != 1 || strings.Contains(joined, "--settings") || strings.Contains(joined, "--sandbox") {
			t.Fatalf("%s: err=%v runs=%v", n, err, runs)
		}
		if len(notices) != 1 || !strings.Contains(notices[0], "runs without a sandbox") ||
			!strings.Contains(notices[0], "To fix it, allow unprivileged user namespaces") {
			t.Fatalf("%s notices = %v", n, notices)
		}
	}
}

func TestTheDenyListCoversTheOtherAgentsLoginsButNotTheirOwn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	settings := func(n harness.Name) string {
		runs, _, _ := setupRuns(t, n, nil, nil)
		return strings.Join(runs[0], " ")
	}
	claude := settings(harness.Claude)
	if !strings.Contains(claude, home+`/.claude/.credentials.json"`) || strings.Contains(claude, home+`/.claude"`) ||
		!strings.Contains(claude, home+`/.grok"`) || !strings.Contains(claude, home+`/.codex"`) {
		t.Fatalf("claude's deny list: %s", claude)
	}
	defer harness.StubCodexSandbox("")()
	codex := settings(harness.Codex)
	for _, d := range []string{"/.claude", "/.grok", "/.codex"} {
		if !strings.Contains(codex, `"`+home+d+`"="deny"`) {
			t.Fatalf("codex's deny list is missing %s: %s", d, codex)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", home+"/elsewhere")
	if claude := settings(harness.Claude); !strings.Contains(claude, home+`/elsewhere/.credentials.json"`) {
		t.Fatalf("CLAUDE_CONFIG_DIR's login file is not denied: %s", claude)
	}
}
