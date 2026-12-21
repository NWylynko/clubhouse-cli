package conductor_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/sandbox"
	"github.com/nwylynko/clubhouse-cli/session"
)

const srtStubHarness = `#!/bin/sh
r="$CLUB_SRT_E2E_REPORT"
try() { name=$1; shift; if "$@" >/dev/null 2>&1; then echo "$name: allowed" >>"$r"; else echo "$name: blocked" >>"$r"; fi; }
try ssh-read cat "$HOME/.ssh/id_rsa"
try other-session-read cat "$CLUB_SRT_E2E_OTHER"
try outside-write sh -c 'echo x > "$HOME/outside-write"'
try lan-via-proxy curl -fsS -m 5 -o /dev/null "$CLUB_SRT_E2E_LAN"
try lan-direct curl -fsS -m 5 --noproxy '*' -o /dev/null "$CLUB_SRT_E2E_LAN"
try checkout-write sh -c 'echo x > ./.srt-e2e-probe && rm ./.srt-e2e-probe'
try tmp-write sh -c 'echo x > /tmp/.srt-e2e-probe-$$ && rm /tmp/.srt-e2e-probe-$$'
try tmpdir-write sh -c 'echo x > "$CLUB_SRT_E2E_TMPDIR/.srt-e2e-probe-$$" && rm "$CLUB_SRT_E2E_TMPDIR/.srt-e2e-probe-$$"'
try inner-tmpdir-mktemp sh -c 'd=$(mktemp -d "$TMPDIR/srt-e2e.XXXXXX") && rmdir "$d"'
printf '%s\n' 'export function greet(name) {' '  return ` + "`Hello there, ${name}!`" + `;' '}'
`

func TestRealSrtFencesTheHarnessAndTheMergeStillLands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("srt is not used on Windows")
	}
	srt := sandbox.Locate(session.Home())
	if srt == "" {
		t.Skipf("no srt in %s or on PATH: this test needs a real srt (npm @anthropic-ai/sandbox-runtime@%s)", sandbox.ToolDir(session.Home()), sandbox.SrtVersion)
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("the stub harness needs curl to try the LAN")
	}
	gittest.RequireBin(t)

	home := homeOutsideTmp(t)
	clubHome := filepath.Join(home, ".club")
	stubDir := filepath.Join(home, "bin")
	for _, d := range []string{filepath.Join(home, ".ssh"), stubDir, filepath.Join(clubHome, "sessions", "other1")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(home, ".ssh", "id_rsa"), "FAKE-KEY-for-the-srt-e2e-not-a-real-key\n", 0o600)
	other := filepath.Join(clubHome, "sessions", "other1", "secret")
	mustWrite(t, other, "another-sessions-fake-secret\n", 0o600)
	stub := filepath.Join(stubDir, "claude")
	mustWrite(t, stub, srtStubHarness, 0o755)

	if pinned := filepath.Join(sandbox.ToolDir(session.Home()), "node_modules", ".bin", "srt"); srt == pinned {
		dst := sandbox.ToolDir(clubHome)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cp", "-R", sandbox.ToolDir(session.Home()), dst).CombinedOutput(); err != nil {
			t.Fatalf("copy srt into the test's club folder: %v %s", err, out)
		}
		srt = filepath.Join(dst, "node_modules", ".bin", "srt")
	}
	lan, reachable := lanTarget(t)
	report := filepath.Join(t.TempDir(), "report.txt")
	t.Setenv("PATH", filepath.Dir(srt)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("CLUB_HOME", clubHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CLUB_SRT_E2E_REPORT", report)
	t.Setenv("CLUB_SRT_E2E_OTHER", other)
	t.Setenv("CLUB_SRT_E2E_LAN", lan)
	t.Setenv("CLUB_SRT_E2E_TMPDIR", os.TempDir())
	conductor.ResetSandboxNotes()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	st := sandbox.Detect(ctx, clubHome)
	if !st.Usable {
		t.Skipf("srt at %s cannot sandbox on this machine: %s", st.Srt, st.Reason)
	}
	t.Logf("LAN target %s, reachable without the sandbox: %v", lan, reachable)
	if reachable {
		if out, err := exec.CommandContext(ctx, "curl", "-fsS", "-m", "5", "--noproxy", "*", "-o", "/dev/null", lan).CombinedOutput(); err != nil {
			t.Fatalf("control: %s should be reachable without the sandbox: %v %s", lan, err, out)
		}
	} else {
		t.Logf("this machine has no private IPv4 address; the stub tries %s, which nothing here answers", lan)
	}

	pin := "srte2e"
	box, err := canonical.Create(ctx, filepath.Join(clubHome, "sessions", pin), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)
	base := "export function greet(name) {\n  return `Hello, ${name}!`;\n}\n"
	seed := filepath.Join(home, "seed")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	writeCommitPush(t, ctx, sc, seed, "greet.js", base, "seed", "main")
	alice := filepath.Join(home, "alice")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, alice); err != nil {
		t.Fatal(err)
	}
	ac := &sbGit.Cmd{Dir: alice, Env: sbGit.SessionIdentity("alice", pin).EnvVars()}
	if err := ac.Run(ctx, "checkout", "-B", "client/alice", "origin/main"); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, ctx, ac, alice, "greet.js", "export function greet(name) {\n  return `Hey, ${name}!`;\n}\n", "alice", "client/alice")
	writeCommitPush(t, ctx, sc, seed, "greet.js", "export function greet(name) {\n  return `Welcome, ${name}.`;\n}\n", "main side", "main")

	merger := &conductor.Merger{
		Host:    box,
		ID:      sbGit.SessionIdentity("conductor", pin),
		Resolve: conductor.HarnessResolver(&harness.Client{Name: harness.Claude, Bin: stub}),
	}
	for i := 0; i < 4; i++ {
		if err := merger.Tick(ctx); err != nil {
			t.Fatalf("merger tick: %v", err)
		}
		if ahead, _ := box.BranchesAheadOfMain(ctx); len(ahead) == 0 {
			break
		}
	}
	if merger.HarnessCalls.Load() == 0 {
		t.Fatal("the conflict never reached the harness")
	}
	if body := readMain(ctx, t, box, "greet.js"); !strings.Contains(body, "Hello there") {
		t.Fatalf("the merge under srt did not land the harness's resolution; main has:\n%s", body)
	}

	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatalf("the stub never reported: %v", err)
	}
	got := string(b)
	t.Logf("what the harness could do under srt:\n%s", got)
	wants := []string{
		"ssh-read: blocked", "other-session-read: blocked", "outside-write: blocked",
		"lan-via-proxy: blocked", "lan-direct: blocked", "checkout-write: allowed",
		"tmp-write: allowed", "tmpdir-write: allowed",
	}
	if runtime.GOOS == "darwin" {
		wants = append(wants, "inner-tmpdir-mktemp: allowed")
	}
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("want %q", want)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "outside-write")); !os.IsNotExist(err) {
		t.Errorf("the harness wrote outside its checkout (err=%v)", err)
	}
}

func lanTarget(t *testing.T) (string, bool) {
	t.Helper()
	var pick net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.To4() == nil || !ipn.IP.IsPrivate() {
			continue
		}
		if pick == nil || strings.HasPrefix(ipn.IP.String(), "192.168.") {
			pick = ipn.IP
		}
	}
	if pick == nil {
		return "http://192.168.77.1:9/", false
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(pick.String(), "0"))
	if err != nil {
		t.Fatalf("listen on %s: %v", pick, err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "lan") })}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String() + "/", true
}

func mustWrite(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}
