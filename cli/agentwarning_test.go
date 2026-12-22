package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeClaude(t *testing.T, version string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\n--version) " + version + " ;;\nauth) echo '{\"loggedIn\": true}' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func notInContainer(t *testing.T, in bool) {
	t.Helper()
	prev := inContainer
	inContainer = func() bool { return in }
	t.Cleanup(func() { inContainer = prev })
}

func setupScreen(t *testing.T) string {
	t.Helper()
	var out bytes.Buffer
	sb := startSandboxSetup(context.Background(), NewRootCmd(), &out)
	sb.report(context.Background(), &out)
	return out.String()
}

const oldClaudeWarning = "Claude Code 2.1.300 is too old for club's sandbox, so club's setup agent runs without one. For your security, update it: `claude update`"

func TestAnOutdatedAgentIsWarnedAboutOnceNextToTheSandboxLine(t *testing.T) {
	withSandboxFakes(t, true)
	notInContainer(t, false)
	fakeClaude(t, `echo "2.1.300 (Claude Code)"`)
	out := setupScreen(t)
	if n := strings.Count(out, oldClaudeWarning); n != 1 {
		t.Fatalf("want the warning once, got %d:\n%s", n, out)
	}
	sandboxAt, warnAt := strings.Index(out, "  sandbox "), strings.Index(out, "  warning   "+oldClaudeWarning)
	if sandboxAt < 0 || warnAt < sandboxAt {
		t.Fatalf("the warning should follow the sandbox line:\n%s", out)
	}
}

func TestACurrentOrUnknownAgentVersionGetsNoWarning(t *testing.T) {
	for name, version := range map[string]string{
		"current": `echo "2.1.352 (Claude Code)"`,
		"unknown": `echo "something else"`,
		"failing": `exit 1`,
	} {
		t.Run(name, func(t *testing.T) {
			withSandboxFakes(t, true)
			notInContainer(t, false)
			fakeClaude(t, version)
			if out := setupScreen(t); strings.Contains(out, "warning") || strings.Contains(out, "too old") {
				t.Fatalf("no warning expected:\n%s", out)
			}
		})
	}
}

func TestNoAgentWarningInAContainer(t *testing.T) {
	withSandboxFakes(t, true)
	notInContainer(t, true)
	fakeClaude(t, `echo "2.1.300 (Claude Code)"`)
	if out := setupScreen(t); strings.Contains(out, "too old") {
		t.Fatalf("a container or box can't act on the warning:\n%s", out)
	}
}

func TestASlowVersionCheckDoesNotHoldUpTheSetupScreen(t *testing.T) {
	withSandboxFakes(t, true)
	notInContainer(t, false)
	bound := shortReportWait(t)
	fakeClaude(t, `/bin/sleep 5; echo "2.1.300 (Claude Code)"`)
	start := time.Now()
	out := setupScreen(t)
	if d := time.Since(start); d > bound+2*time.Second {
		t.Fatalf("the setup screen waited %s on the version check (bound %s)", d, bound)
	}
	if strings.Contains(out, "too old") {
		t.Fatalf("a check that hadn't finished can't warn:\n%s", out)
	}
}

func TestDoctorGivesTheSameWarning(t *testing.T) {
	withSandboxFakes(t, true)
	notInContainer(t, false)
	fakeClaude(t, `echo "2.1.300 (Claude Code)"`)
	code, out, errb := run("doctor")
	if code != 0 {
		t.Fatalf("club doctor exited %d: %s", code, errb)
	}
	if n := strings.Count(out, oldClaudeWarning); n != 1 {
		t.Fatalf("doctor should give the same warning once, got %d:\n%s", n, out)
	}
}
