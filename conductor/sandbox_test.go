package conductor_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/logx"
)

func homeOutsideTmp(t *testing.T) string {
	t.Helper()
	real, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home directory: %v", err)
	}
	dir, err := os.MkdirTemp(real, ".club-sandbox-test-")
	if err != nil {
		t.Skipf("cannot make a folder in %s: %v", real, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

type sandboxWorld struct {
	home, clubHome, workDir string
}

func newSandboxWorld(t *testing.T, srt string) sandboxWorld {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("srt is not used on Windows")
	}
	home := homeOutsideTmp(t)
	w := sandboxWorld{home: home, clubHome: filepath.Join(home, ".club")}
	w.workDir = filepath.Join(w.clubHome, "sessions", "sbx001", ".scratch", "merge")
	if err := os.MkdirAll(w.workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.workDir, "a.txt"), []byte("<<<<<<< ours\na\n=======\nb\n>>>>>>> theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pathDir := filepath.Join(home, "bin")
	if err := os.MkdirAll(pathDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLUB_HOME", w.clubHome)
	t.Setenv("PATH", pathDir)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	conductor.ResetSandboxNotes()
	t.Cleanup(conductor.SetSandboxGOOS("linux"))
	if srt != "" {
		if err := os.WriteFile(filepath.Join(pathDir, "srt"), []byte("#!/bin/sh\n"+srt+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func captureClient(name harness.Name) (*harness.Client, func() (string, []string)) {
	var mu sync.Mutex
	var bin string
	var args []string
	c := &harness.Client{Name: name, Bin: "/opt/harness/" + string(name)}
	c.Run = func(_ context.Context, b string, a []string, _, _ string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		bin, args = b, a
		return "resolved", nil
	}
	return c, func() (string, []string) {
		mu.Lock()
		defer mu.Unlock()
		return bin, args
	}
}

func resolveOnce(t *testing.T, c *harness.Client, workDir string) {
	t.Helper()
	resolve := conductor.HarnessResolver(c)
	if _, err := resolve(context.Background(), workDir, "client/alice", "intent", []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
}

func logLines(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var lines []string
	remove := logx.AddSink(func(_ time.Time, level, component, message string) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, level+" "+component+": "+message)
	})
	t.Cleanup(remove)
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(lines)
	}
}

func TestWithoutSrtTheConductorRunsClaudeExactlyAsBefore(t *testing.T) {
	w := newSandboxWorld(t, "")
	logs := logLines(t)
	c, saw := captureClient(harness.Claude)
	resolveOnce(t, c, w.workDir)
	bin, args := saw()
	if bin != "/opt/harness/claude" {
		t.Fatalf("ran %s, want the harness itself", bin)
	}
	if len(args) != 7 || args[0] != "-p" || args[1] != "--output-format" || args[2] != "text" ||
		args[3] != "--system-prompt" || args[5] != "--dangerously-skip-permissions" || !strings.Contains(args[6], "a.txt") {
		t.Fatalf("argv changed without srt: %q", args)
	}
	if _, err := os.Stat(filepath.Join(w.clubHome, "sandbox")); !os.IsNotExist(err) {
		t.Fatalf("no srt, so nothing should be written for it (err=%v)", err)
	}
	for _, l := range logs() {
		if strings.Contains(strings.ToLower(l), "sandbox") || strings.Contains(l, "srt") {
			t.Fatalf("without srt the conductor says nothing about a sandbox: %q", l)
		}
	}
}

func TestWithSrtTheConductorRunsClaudeInsideIt(t *testing.T) {
	w := newSandboxWorld(t, "exit 0")
	c, saw := captureClient(harness.Claude)
	resolveOnce(t, c, w.workDir)
	bin, args := saw()
	if bin != filepath.Join(w.home, "bin", "srt") {
		t.Fatalf("ran %s %q, want the srt found", bin, args)
	}
	if len(args) < 4 || args[0] != "--settings" || args[2] != "--" {
		t.Fatalf("argv %q, want srt --settings <file> -- …", args)
	}
	at := slices.Index(args, "/opt/harness/claude")
	if at < 0 || args[at+1] != "-p" || !slices.Contains(args[at:], "--dangerously-skip-permissions") {
		t.Fatalf("claude's own argv must follow srt's, unchanged: %q", args)
	}
	b, err := os.ReadFile(args[1])
	if err != nil {
		t.Fatalf("settings file: %v", err)
	}
	for _, want := range []string{"api.anthropic.com", "platform.claude.com", filepath.Join(w.home, ".ssh"), w.workDir, "192.168.0.0/16"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("settings are missing %s:\n%s", want, b)
		}
	}
	for _, a := range args[:at] {
		if strings.HasPrefix(a, "TMPDIR=") || strings.HasPrefix(a, "CLAUDE_CODE_TMPDIR=") {
			t.Fatalf("on Linux srt's own TMPDIR is left as it was: %q", args)
		}
	}
}

func TestSrtThatCannotSandboxHereLeavesClaudeAsBefore(t *testing.T) {
	w := newSandboxWorld(t, `echo "bwrap: No permissions to create new namespace" >&2; exit 1`)
	logs := logLines(t)
	c, saw := captureClient(harness.Claude)
	resolveOnce(t, c, w.workDir)
	resolveOnce(t, c, w.workDir)
	if bin, args := saw(); bin != "/opt/harness/claude" || args[0] != "-p" {
		t.Fatalf("ran %s %q, want claude as before", bin, args)
	}
	n := 0
	for _, l := range logs() {
		if strings.Contains(l, "No permissions to create new namespace") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want the reason logged once, got %d:\n%s", n, strings.Join(logs(), "\n"))
	}
}

func TestGrokStaysUnsandboxedAndTheConductorSaysSoOnce(t *testing.T) {
	w := newSandboxWorld(t, "exit 0")
	logs := logLines(t)
	c, saw := captureClient(harness.Grok)
	resolveOnce(t, c, w.workDir)
	resolveOnce(t, c, w.workDir)
	bin, args := saw()
	if bin != "/opt/harness/grok" || !slices.Contains(args, "--always-approve") {
		t.Fatalf("grok must run exactly as before: %s %q", bin, args)
	}
	n := 0
	for _, l := range logs() {
		if strings.Contains(l, "grok") && strings.Contains(l, "without a sandbox") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want one line saying grok runs without a sandbox, got %d:\n%s", n, strings.Join(logs(), "\n"))
	}
}

func TestCodexKeepsItsOwnSandboxAndIsNotWrapped(t *testing.T) {
	w := newSandboxWorld(t, "exit 0")
	c, saw := captureClient(harness.Codex)
	resolveOnce(t, c, w.workDir)
	if bin, _ := saw(); bin != "/opt/harness/codex" {
		t.Fatalf("ran %s", bin)
	}
}

func TestTheFixerAndTheScaffolderRunClaudeInsideSrtToo(t *testing.T) {
	w := newSandboxWorld(t, "exit 0")
	srt := filepath.Join(w.home, "bin", "srt")

	c, saw := captureClient(harness.Claude)
	c.Dir = w.workDir
	c.Run = func(_ context.Context, b string, a []string, _, _ string) (string, error) {
		if b != srt {
			t.Errorf("fixer ran %s %q", b, a)
		}
		return `{"path":"a.txt","content":"x"}`, nil
	}
	if _, _, err := conductor.HarnessFixer(c)(context.Background(), "boom", map[string]string{"a.txt": "y"}); err != nil {
		t.Fatal(err)
	}
	_ = saw

	a := &harness.Client{Name: harness.Claude, Bin: "/opt/harness/claude"}
	var agentBin string
	a.RunAgent = func(_ context.Context, b string, _ []string, _ string, _ io.Writer) error {
		agentBin = b
		return nil
	}
	if err := conductor.HarnessScaffolder(a)(context.Background(), w.workDir, "build it", nil); err != nil {
		t.Fatal(err)
	}
	if agentBin != srt {
		t.Fatalf("scaffolder ran %s", agentBin)
	}
}

func TestOnMacOSTheConductorRunsClaudeInsideSrt(t *testing.T) {
	w := newSandboxWorld(t, "exit 0")
	t.Cleanup(conductor.SetSandboxGOOS("darwin"))
	logs := logLines(t)
	c, saw := captureClient(harness.Claude)
	resolveOnce(t, c, w.workDir)
	bin, args := saw()
	if bin != filepath.Join(w.home, "bin", "srt") || len(args) < 3 || args[0] != "--settings" || args[2] != "--" {
		t.Fatalf("on macOS claude must run inside srt: %s %q", bin, args)
	}
	if at := slices.Index(args, "/opt/harness/claude"); at < 0 || args[at+1] != "-p" {
		t.Fatalf("claude's own argv must follow srt's, unchanged: %q", args)
	}
	b, err := os.ReadFile(args[1])
	if err != nil {
		t.Fatalf("settings file: %v", err)
	}
	for _, want := range []string{"api.anthropic.com", "platform.claude.com", filepath.Join(w.home, ".ssh"), w.workDir, "192.168.0.0/16"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("settings are missing %s:\n%s", want, b)
		}
	}
	for _, l := range logs() {
		if strings.Contains(l, "isn't verified") {
			t.Fatalf("macOS is covered now, but the conductor said %q", l)
		}
	}
	tmp := filepath.Join(w.clubHome, "sandbox", "sbx001", "cache", "tmp")
	if !slices.Contains(args, "TMPDIR="+tmp) || !slices.Contains(args, "CLAUDE_CODE_TMPDIR="+tmp) {
		t.Fatalf("on macOS claude gets club's own temp folder %s inside srt: %q", tmp, args)
	}
}

func TestOnAnOSSrtDoesNotCoverTheConductorRunsClaudeAsBeforeAndSaysSoOnce(t *testing.T) {
	w := newSandboxWorld(t, "exit 0")
	t.Cleanup(conductor.SetSandboxGOOS("freebsd"))
	logs := logLines(t)
	c, saw := captureClient(harness.Claude)
	resolveOnce(t, c, w.workDir)
	resolveOnce(t, c, w.workDir)
	bin, args := saw()
	if bin != "/opt/harness/claude" || args[0] != "-p" || slices.Contains(args, "--settings") {
		t.Fatalf("on freebsd claude must run exactly as before: %s %q", bin, args)
	}
	if _, err := os.Stat(filepath.Join(w.clubHome, "sandbox")); !os.IsNotExist(err) {
		t.Fatalf("on freebsd srt is not probed and no settings are written (err=%v)", err)
	}
	n := 0
	for _, l := range logs() {
		if strings.Contains(l, "srt on freebsd isn't verified yet: the conductor runs claude without a sandbox") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want the freebsd line once, got %d:\n%s", n, strings.Join(logs(), "\n"))
	}
}

func TestOnMacOSWithoutSrtNothingIsSaid(t *testing.T) {
	w := newSandboxWorld(t, "")
	t.Cleanup(conductor.SetSandboxGOOS("darwin"))
	logs := logLines(t)
	c, saw := captureClient(harness.Claude)
	resolveOnce(t, c, w.workDir)
	if bin, _ := saw(); bin != "/opt/harness/claude" {
		t.Fatalf("ran %s", bin)
	}
	if l := logs(); len(l) != 0 {
		t.Fatalf("no srt, so nothing to say: %q", l)
	}
}

func TestClubSandboxOffRunsClaudeAsBeforeEvenWithAUsableSrt(t *testing.T) {
	w := newSandboxWorld(t, "exit 0")
	t.Setenv("CLUB_SANDBOX", "off")
	logs := logLines(t)
	c, saw := captureClient(harness.Claude)
	resolveOnce(t, c, w.workDir)
	if bin, args := saw(); bin != "/opt/harness/claude" || args[0] != "-p" {
		t.Fatalf("CLUB_SANDBOX=off ran %s %q, want claude exactly as before", bin, args)
	}
	if _, err := os.Stat(filepath.Join(w.clubHome, "sandbox")); !os.IsNotExist(err) {
		t.Fatalf("CLUB_SANDBOX=off still probed srt or wrote settings (err=%v)", err)
	}
	for _, l := range logs() {
		if strings.Contains(l, "srt") {
			t.Fatalf("CLUB_SANDBOX=off: the conductor says nothing about srt, said %q", l)
		}
	}
}
