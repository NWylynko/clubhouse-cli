package harness_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func fakeBin(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	body := "#!/bin/sh\necho \"$*\" >> \"" + filepath.Join(dir, name+".calls") + "\"\n" + script
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func calls(t *testing.T, dir, name string) []string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(dir, name+".calls"))
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(data)), " ", "_"))
}

func onlyPath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	return dir
}

const claudeLoggedOut = `if [ "$1 $2" = "auth status" ]; then
  echo '{"loggedIn": false, "authMethod": "none"}'
  exit 1
fi
echo '{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}'
exit 1
`

const claudeLoggedIn = `if [ "$1 $2" = "auth status" ]; then
  echo '{"loggedIn": true, "authMethod": "claude.ai"}'
  exit 0
fi
exit 0
`

func TestClaudeLoginIsReadFromAuthStatus(t *testing.T) {
	dir := onlyPath(t)
	fakeBin(t, dir, "claude", claudeLoggedOut)

	l := harness.CheckLogin(context.Background(), harness.Claude)
	if l.State != harness.LoggedOut {
		t.Fatalf("state = %v, want LoggedOut", l.State)
	}
	if !strings.Contains(l.Fix(), "/login") {
		t.Fatalf("fix %q does not say how to log in", l.Fix())
	}
	if got := calls(t, dir, "claude"); len(got) != 1 || got[0] != "auth_status" {
		t.Fatalf("the preflight ran claude with %q — it may only ever ask `auth status`, never send a prompt", got)
	}
}

func TestALoggedInClaudePassesThePreflight(t *testing.T) {
	dir := onlyPath(t)
	fakeBin(t, dir, "claude", claudeLoggedIn)
	if l := harness.CheckLogin(context.Background(), harness.Claude); l.State != harness.LoggedIn {
		t.Fatalf("state = %v, want LoggedIn", l.State)
	}
}

func TestAClaudeWithoutAuthStatusIsUnknownNotLoggedOut(t *testing.T) {
	dir := onlyPath(t)
	fakeBin(t, dir, "claude", `echo "error: unknown command 'auth'" >&2; exit 1`)
	if l := harness.CheckLogin(context.Background(), harness.Claude); l.State != harness.LoginUnknown {
		t.Fatalf("state = %v, want LoginUnknown — an old claude must not be refused", l.State)
	}
}

func TestCodexLoginIsReadFromLoginStatus(t *testing.T) {
	dir := onlyPath(t)
	fakeBin(t, dir, "codex", `[ "$1 $2" = "login status" ] && { echo "Not logged in"; exit 1; }; exit 2`)
	l := harness.CheckLogin(context.Background(), harness.Codex)
	if l.State != harness.LoggedOut {
		t.Fatalf("state = %v, want LoggedOut", l.State)
	}
	if !strings.Contains(l.Fix(), "codex login") {
		t.Fatalf("fix %q does not name `codex login`", l.Fix())
	}

	fakeBin(t, dir, "codex", `[ "$1 $2" = "login status" ] && { echo "Logged in using ChatGPT" >&2; exit 0; }; exit 2`)
	if l := harness.CheckLogin(context.Background(), harness.Codex); l.State != harness.LoggedIn {
		t.Fatalf("state = %v, want LoggedIn", l.State)
	}
}

func TestGrokLoginIsReadFromWhoami(t *testing.T) {
	dir := onlyPath(t)
	fakeBin(t, dir, "grok", `[ "$1" = "whoami" ] && { echo "Not logged in"; exit 0; }; exit 2`)
	l := harness.CheckLogin(context.Background(), harness.Grok)
	if l.State != harness.LoggedOut {
		t.Fatalf("state = %v, want LoggedOut", l.State)
	}
	if !strings.Contains(l.Fix(), "grok login") {
		t.Fatalf("fix %q does not name `grok login`", l.Fix())
	}

	fakeBin(t, dir, "grok", `[ "$1" = "whoami" ] && { echo "Not signed in"; exit 1; }; exit 2`)
	if l := harness.CheckLogin(context.Background(), harness.Grok); l.State != harness.LoggedOut {
		t.Fatalf("grok 1.x signed out: state = %v, want LoggedOut", l.State)
	}

	fakeBin(t, dir, "grok", `[ "$1" = "whoami" ] && { echo "✓ Logged in as a@b.c"; exit 0; }; exit 2`)
	if l := harness.CheckLogin(context.Background(), harness.Grok); l.State != harness.LoggedIn {
		t.Fatalf("state = %v, want LoggedIn", l.State)
	}
}

func TestAHarnessNotOnPathIsUnknown(t *testing.T) {
	onlyPath(t)
	if l := harness.CheckLogin(context.Background(), harness.Claude); l.State != harness.LoginUnknown {
		t.Fatalf("state = %v, want LoginUnknown", l.State)
	}
}

func TestAnAgentRunThatFailsBecauseOfLoginSaysSoPlainly(t *testing.T) {
	dir := onlyPath(t)
	fakeBin(t, dir, "claude", claudeLoggedOut)
	c := harness.Lookup("claude", "")
	if c == nil {
		t.Fatal("fake claude not found on PATH")
	}
	err := c.Agent(context.Background(), dir, "build it", nil)
	var le *harness.LoginError
	if !errors.As(err, &le) {
		t.Fatalf("err = %v, want a *harness.LoginError", err)
	}
	msg := err.Error()
	for _, want := range []string{"claude", "not logged in", "/login"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not mention %q", msg, want)
		}
	}
}

func TestAnAgentRunThatFailsForAnotherReasonIsNotALoginError(t *testing.T) {
	dir := onlyPath(t)
	fakeBin(t, dir, "claude", `if [ "$1 $2" = "auth status" ]; then echo '{"loggedIn": true}'; exit 0; fi; exit 3`)
	c := harness.Lookup("claude", "")
	err := c.Agent(context.Background(), dir, "build it", nil)
	if err == nil {
		t.Fatal("want the run's own error")
	}
	var le *harness.LoginError
	if errors.As(err, &le) {
		t.Fatalf("err = %v is a LoginError, but claude is logged in", err)
	}
}

func clearAuthEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX",
		"CLAUDE_CODE_OAUTH_TOKEN", "OPENAI_API_KEY", "CODEX_API_KEY", "XAI_API_KEY",
	} {
		t.Setenv(k, "")
	}
}

func TestEnvironmentAuthIsNeverRefused(t *testing.T) {
	cases := []struct {
		name   harness.Name
		bin    string
		script string
		env    []string
	}{
		{harness.Claude, "claude", claudeLoggedOut, []string{
			"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_OAUTH_TOKEN",
		}},
		{harness.Codex, "codex", `echo "Not logged in"; exit 1`, []string{"OPENAI_API_KEY", "CODEX_API_KEY"}},
		{harness.Grok, "grok", `echo "Not logged in"; exit 1`, []string{"XAI_API_KEY"}},
	}
	for _, c := range cases {
		for _, env := range c.env {
			t.Run(string(c.name)+"/"+env, func(t *testing.T) {
				dir := onlyPath(t)
				clearAuthEnv(t)
				fakeBin(t, dir, c.bin, c.script)
				if l := harness.CheckLogin(context.Background(), c.name); l.State != harness.LoggedOut {
					t.Fatalf("without %s: state = %v, want LoggedOut", env, l.State)
				}
				t.Setenv(env, "dummy")
				if l := harness.CheckLogin(context.Background(), c.name); l.State == harness.LoggedOut {
					t.Fatalf("%s is set but %s was refused as logged out — env auth must fail open", env, c.name)
				}
			})
		}
	}
}

func TestTheLoginCheckSeesTheSameEnvironmentTheAgentRunsWith(t *testing.T) {
	dir := onlyPath(t)
	clearAuthEnv(t)
	home, cfg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	fakeBin(t, dir, "claude", `echo "HOME=$HOME CFG=$CLAUDE_CONFIG_DIR" >> "`+filepath.Join(dir, "env.seen")+`"
if [ "$1 $2" = "auth status" ]; then echo '{"loggedIn": true}'; exit 0; fi
exit 0
`)
	if l := harness.CheckLogin(context.Background(), harness.Claude); l.State != harness.LoggedIn {
		t.Fatalf("state = %v", l.State)
	}
	if err := harness.Lookup("claude", "").Agent(context.Background(), t.TempDir(), "x", nil); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "env.seen"))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := "HOME=" + home + " CFG=" + cfg
	if len(lines) < 2 || slices.ContainsFunc(lines, func(l string) bool { return l != want }) {
		t.Fatalf("login check and agent saw different environments, want both %q:\n%s", want, data)
	}
}
