package harness_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func strictRun(t *testing.T, name harness.Name, version, hostWhy, codexWhy string, out string, runErr error) (runs [][]string, notices []string, err error) {
	t.Helper()
	defer harness.StubVersion(version)()
	defer harness.StubHostSandbox(hostWhy, "install it")()
	defer harness.StubCodexSandbox(codexWhy)()
	c := &harness.Client{Name: name, Bin: string(name), Notice: func(m string) { notices = append(notices, m) }}
	c.RunAgent = func(_ context.Context, _ string, args []string, _ string, w io.Writer) error {
		runs = append(runs, args)
		_, _ = io.WriteString(w, out)
		return runErr
	}
	err = c.SandboxedAgent(context.Background(), t.TempDir(), "resolve it", io.Discard)
	return runs, notices, err
}

func unsandboxed(args []string) bool {
	return slices.Contains(args, "--dangerously-skip-permissions") ||
		slices.Contains(args, "--dangerously-bypass-approvals-and-sandbox") ||
		(slices.Contains(args, "--always-approve") && !slices.Contains(args, "--sandbox")) ||
		slices.Contains(args, "workspace-write")
}

func TestTheSandboxedAgentNeverRunsWithoutItsSandbox(t *testing.T) {
	cases := []struct {
		name                       string
		harness                    harness.Name
		version, hostWhy, codexWhy string
		out                        string
		runErr                     error
		wantRuns                   int
	}{
		{"claude too old", harness.Claude, "2.1.100", "", "", "", nil, 0},
		{"claude host check", harness.Claude, "2.1.352", "bwrap is missing", "", "", nil, 0},
		{"claude startup error", harness.Claude, "2.1.352", "", "", claudeStartup, errExit1, 1},
		{"codex too old", harness.Codex, "0.120.0", "", "", "", nil, 0},
		{"codex probe", harness.Codex, "0.140.0", "", "bwrap: setting up uid map: Permission denied", "", nil, 0},
		{"grok host check", harness.Grok, "1.0.0", "bwrap is missing", "", "", nil, 0},
		{"grok startup error", harness.Grok, "1.0.0", "", "", grokStartup, errExit1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runs, notices, err := strictRun(t, tc.harness, tc.version, tc.hostWhy, tc.codexWhy, tc.out, tc.runErr)
			if !errors.Is(err, harness.ErrNoSandbox) {
				t.Fatalf("err = %v, want ErrNoSandbox", err)
			}
			if len(runs) != tc.wantRuns {
				t.Fatalf("ran the agent %d time(s), want %d: %q", len(runs), tc.wantRuns, runs)
			}
			for _, args := range runs {
				if unsandboxed(args) {
					t.Fatalf("ran without the sandbox: %q", args)
				}
			}
			if len(notices) != 0 {
				t.Fatalf("notices: %q", notices)
			}
		})
	}
}

func TestTheSandboxedAgentRunsSandboxedWhenItCan(t *testing.T) {
	for _, n := range []harness.Name{harness.Claude, harness.Codex, harness.Grok} {
		version := "2.1.352"
		if n == harness.Codex {
			version = "0.140.0"
		}
		runs, _, err := strictRun(t, n, version, "", "", "", nil)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if len(runs) != 1 || unsandboxed(runs[0]) {
			t.Fatalf("%s: runs = %q", n, runs)
		}
	}
}

func TestAnOrdinaryAgentFailureIsNotReportedAsNoSandbox(t *testing.T) {
	_, _, err := strictRun(t, harness.Claude, "2.1.352", "", "", claudeTurn, errExit1)
	if err == nil || errors.Is(err, harness.ErrNoSandbox) {
		t.Fatalf("err = %v", err)
	}
}

func TestSandboxProblemMatchesWhatTheSandboxedAgentWouldDo(t *testing.T) {
	defer harness.StubVersion("2.1.352")()
	defer harness.StubCodexSandbox("")()
	c := &harness.Client{Name: harness.Claude, Bin: "claude"}
	func() {
		defer harness.StubHostSandbox("", "")()
		if p := c.SandboxProblem(context.Background(), t.TempDir()); p != "" {
			t.Fatalf("problem = %q", p)
		}
	}()
	defer harness.StubHostSandbox("bwrap is missing", "install it")()
	if p := c.SandboxProblem(context.Background(), t.TempDir()); p == "" {
		t.Fatal("no problem reported when the host can't start the sandbox")
	}
}
