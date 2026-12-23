package conductor_test

import (
	"context"
	"encoding/json"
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

const fakeAgent = `#!/bin/sh
case "$1" in
--version) if [ -n "$FAKE_SLOW_VERSION" ]; then echo x >> "$FAKE_LOG/versions"; sleep "$FAKE_SLOW_VERSION"; fi
	echo "${FAKE_VERSION:-2.1.352} (Claude Code)"; exit 0 ;;
auth|whoami|login) echo '{"loggedIn": true}'; exit 0 ;;
sandbox) echo "$*" >> "$FAKE_LOG/precheck"
	if [ -n "$FAKE_NO_SANDBOX" ]; then
		echo "bwrap: No permissions to create a new namespace, likely because the kernel does not allow it" >&2
		exit 1
	fi
	exit 0 ;;
esac
run="$FAKE_LOG/run.$$"
mkdir -p "$run"
pwd > "$run/cwd"
ls -A > "$run/cwd-contents"
for a in "$@"; do printf '%s\n--ARG--\n' "$a"; done > "$run/args"
env > "$run/env"
if [ -f .grok/sandbox.toml ]; then cp .grok/sandbox.toml "$run/grok-profile"; fi
if [ ! -t 0 ]; then cat > "$run/stdin"; fi
case " $* " in
*" --sandbox club-setup "*) if [ -n "$FAKE_NO_SANDBOX" ]; then
	echo "error: this sandbox could not enforce its deny list on Linux: bwrap exec failed. Install bubblewrap" >&2
	exit 1
fi ;;
*" --settings "*) if [ -n "$FAKE_NO_SANDBOX" ]; then
	echo "Error: sandbox required but unavailable: bubblewrap (bwrap) not installed · install bubblewrap" >&2
	exit 1
fi
if [ -n "$FAKE_REFUSE" ]; then
	echo '{"type":"user","message":{"content":[{"type":"tool_result","is_error":true,"content":"Sandbox is required but failed to initialize: bwrap: setting up uid map: Permission denied"}]}}'
	exit 0
fi ;;
esac
if [ -n "$FAKE_FAIL" ]; then exit 3; fi
if [ -n "$FAKE_SPAWN" ]; then sleep 60 & echo $! > "$FAKE_LOG/child"; wait; fi
if [ -n "$FAKE_DELAY" ]; then sleep "$FAKE_DELAY"; fi
printf '%s\n' "${FAKE_REPLY:-ok}"
`

type agentRun struct {
	cwd, cwdContents, stdin, env, grokProfile string
	args                                      []string
}

type fakeWorld struct {
	home, clubHome, bin, log string
}

func newFakeWorld(t *testing.T, name string) fakeWorld {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake agents")
	}
	root := t.TempDir()
	w := fakeWorld{home: filepath.Join(root, "home"), log: filepath.Join(root, "log")}
	w.clubHome = filepath.Join(w.home, ".club")
	w.bin = filepath.Join(root, "bin", name)
	for _, d := range []string{w.clubHome, filepath.Dir(w.bin), w.log} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(w.bin, []byte(fakeAgent), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"bwrap": "#!/bin/sh\nif [ -n \"$FAKE_NO_USERNS\" ]; then echo 'bwrap: No permissions to create a new namespace' >&2; exit 1; fi\nexit 0\n",
		"socat": "#!/bin/sh\nexit 0\n",
	} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(w.bin), name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", filepath.Dir(w.bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", w.home)
	t.Setenv("CLUB_HOME", w.clubHome)
	t.Setenv("FAKE_LOG", w.log)
	t.Setenv("CLUB_MEMBER_SECRET", "member-secret")
	t.Setenv("GH_TOKEN", "gh-secret")
	t.Setenv("OPENAI_API_KEY", "other-agents-key")
	t.Setenv("ANTHROPIC_API_KEY", "claude-key")
	conductor.ResetSetupNotes()
	return w
}

func (w fakeWorld) runs(t *testing.T) []agentRun {
	t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(w.log, "run.*"))
	var out []agentRun
	for _, d := range dirs {
		read := func(name string) string {
			b, _ := os.ReadFile(filepath.Join(d, name))
			return string(b)
		}
		r := agentRun{cwd: strings.TrimSpace(read("cwd")), cwdContents: read("cwd-contents"), stdin: read("stdin"),
			env: read("env"), grokProfile: read("grok-profile")}
		r.args = strings.Split(read("args"), "\n--ARG--\n")
		r.args = r.args[:len(r.args)-1]
		out = append(out, r)
	}
	return out
}

func (r agentRun) has(flag, value string) bool {
	for i, a := range r.args {
		if a == flag && (value == "" || (i+1 < len(r.args) && r.args[i+1] == value)) {
			return true
		}
	}
	return false
}

func (r agentRun) after(flag string) string {
	for i, a := range r.args {
		if a == flag && i+1 < len(r.args) {
			return r.args[i+1]
		}
	}
	return ""
}

func checkScrubbedEnv(t *testing.T, r agentRun, keeps string) {
	t.Helper()
	for _, gone := range []string{"CLUB_MEMBER_SECRET=", "GH_TOKEN=", "OPENAI_API_KEY="} {
		if strings.Contains(r.env, gone) {
			t.Fatalf("the agent's environment still has %s", gone)
		}
	}
	if !strings.Contains(r.env, keeps) {
		t.Fatalf("the agent lost its own sign-in variable %s", keeps)
	}
}

func conflictDir(t *testing.T, ending string) string {
	t.Helper()
	dir := t.TempDir()
	body := "<<<<<<< ours\na\n=======\nb\n>>>>>>> theirs" + ending
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTheMergerRunsClaudeWithNoToolsInAnEmptyFolder(t *testing.T) {
	w := newFakeWorld(t, "claude")
	t.Setenv("FAKE_REPLY", "b")
	work := conflictDir(t, "\n\n")
	resolve := conductor.HarnessResolver(&harness.Client{Name: harness.Claude, Bin: w.bin})
	files, err := resolve(context.Background(), work, "client/alice", "intent", []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if files["a.txt"] != "b\n\n" {
		t.Fatalf("the resolved file lost its ending: %q", files["a.txt"])
	}
	runs := w.runs(t)
	if len(runs) != 1 {
		t.Fatalf("want one claude run, got %d", len(runs))
	}
	r := runs[0]
	for _, want := range [][2]string{{"-p", ""}, {"--tools", ""}, {"--disallowedTools", "mcp__*"}, {"--strict-mcp-config", ""},
		{"--setting-sources", ""}, {"--output-format", "text"}} {
		if !r.has(want[0], want[1]) {
			t.Fatalf("claude args miss %s %q: %q", want[0], want[1], r.args)
		}
	}
	if r.after("--tools") != "" || r.after("--setting-sources") != "" {
		t.Fatalf("--tools and --setting-sources must be empty: %q", r.args)
	}
	if !strings.Contains(r.after("--system-prompt"), "merger") {
		t.Fatalf("no merger system prompt: %q", r.args)
	}
	for _, a := range r.args {
		if a == "--dangerously-skip-permissions" || a == "--permission-mode" || strings.Contains(a, ">>>>>>> theirs") {
			t.Fatalf("the merger must not bypass permissions or pass the file as an argument: %q", r.args)
		}
	}
	if !strings.Contains(r.stdin, ">>>>>>> theirs") {
		t.Fatalf("the conflicted file did not go to claude on stdin: %q", r.stdin)
	}
	if r.cwd == work || strings.HasPrefix(r.cwd, work) || r.cwdContents != "" {
		t.Fatalf("claude ran in %s (contents %q), want an empty folder that is not the project", r.cwd, r.cwdContents)
	}
	checkScrubbedEnv(t, r, "ANTHROPIC_API_KEY=claude-key")
}

func TestTheResolverKeepsTheOriginalFileEnding(t *testing.T) {
	for _, ending := range []string{"", "\n", "\n\n", "\r\n"} {
		resolve := conductor.HarnessResolver(harness.Fake(func(_ context.Context, _, _ string) (string, error) {
			return "b", nil
		}))
		files, err := resolve(context.Background(), conflictDir(t, ending), "client/alice", "", []string{"a.txt"})
		if err != nil {
			t.Fatal(err)
		}
		if files["a.txt"] != "b"+ending {
			t.Fatalf("ending %q: got %q", ending, files["a.txt"])
		}
	}
}

func TestTheErrorWatcherRunsClaudeWithNoTools(t *testing.T) {
	w := newFakeWorld(t, "claude")
	t.Setenv("FAKE_REPLY", `{"path":"a.txt","content":"fixed\n"}`)
	fix := conductor.HarnessFixer(&harness.Client{Name: harness.Claude, Bin: w.bin})
	if _, _, err := fix(context.Background(), "Error: boom", map[string]string{"a.txt": "broken\n"}); err != nil {
		t.Fatal(err)
	}
	r := w.runs(t)[0]
	if !r.has("--tools", "") || slices.Contains(r.args, "--dangerously-skip-permissions") || !strings.Contains(r.stdin, "broken") {
		t.Fatalf("the error-watcher's claude run: %q stdin %q", r.args, r.stdin)
	}
}

type claudeSandbox struct {
	Sandbox struct {
		Enabled                  bool `json:"enabled"`
		FailIfUnavailable        bool `json:"failIfUnavailable"`
		AllowUnsandboxedCommands bool `json:"allowUnsandboxedCommands"`
		Filesystem               struct {
			DenyRead  []string `json:"denyRead"`
			AllowRead []string `json:"allowRead"`
		} `json:"filesystem"`
		Network map[string]any `json:"network"`
	} `json:"sandbox"`
}

func scaffoldOnce(t *testing.T, c *harness.Client, dir string) {
	t.Helper()
	if err := conductor.HarnessScaffolder(c)(context.Background(), dir, "scaffold it", nil); err != nil {
		t.Fatal(err)
	}
}

func TestSetupRunsClaudeInItsOwnSandbox(t *testing.T) {
	w := newFakeWorld(t, "claude")
	dir := t.TempDir()
	scaffoldOnce(t, &harness.Client{Name: harness.Claude, Bin: w.bin}, dir)
	runs := w.runs(t)
	if len(runs) != 1 {
		t.Fatalf("want one claude run, got %d", len(runs))
	}
	r := runs[0]
	if r.cwd != dir {
		t.Fatalf("setup ran in %s, want %s", r.cwd, dir)
	}
	for _, want := range [][2]string{{"--tools", "Bash"}, {"--disallowedTools", "mcp__*"}, {"--strict-mcp-config", ""},
		{"--setting-sources", ""}, {"--permission-mode", "bypassPermissions"}} {
		if !r.has(want[0], want[1]) {
			t.Fatalf("claude args miss %s %q: %q", want[0], want[1], r.args)
		}
	}
	if slices.Contains(r.args, "--dangerously-skip-permissions") {
		t.Fatalf("sandboxed setup must not pass the bypass flag: %q", r.args)
	}
	var s claudeSandbox
	if err := json.Unmarshal([]byte(r.after("--settings")), &s); err != nil {
		t.Fatalf("--settings: %v", err)
	}
	sb := s.Sandbox
	if !sb.Enabled || !sb.FailIfUnavailable || sb.AllowUnsandboxedCommands || sb.Network != nil {
		t.Fatalf("sandbox settings: %+v", sb)
	}
	for _, want := range []string{filepath.Join(w.home, ".ssh"), filepath.Join(w.home, ".aws"), filepath.Join(w.home, ".config", "gh"),
		filepath.Join(w.home, "Library", "Keychains"), w.clubHome} {
		if !slices.Contains(sb.Filesystem.DenyRead, want) {
			t.Fatalf("denyRead misses %s: %v", want, sb.Filesystem.DenyRead)
		}
	}
	if !slices.Contains(sb.Filesystem.AllowRead, dir) {
		t.Fatalf("the project folder must stay readable: %v", sb.Filesystem.AllowRead)
	}
	checkScrubbedEnv(t, r, "ANTHROPIC_API_KEY=claude-key")
}

func TestTheProjectFolderIsNotDeniedEvenInsideClubsHome(t *testing.T) {
	w := newFakeWorld(t, "claude")
	dir := filepath.Join(w.clubHome, "sessions", "abc123", "work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	scaffoldOnce(t, &harness.Client{Name: harness.Claude, Bin: w.bin}, dir)
	var s claudeSandbox
	if err := json.Unmarshal([]byte(w.runs(t)[0].after("--settings")), &s); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(s.Sandbox.Filesystem.DenyRead, w.clubHome) {
		t.Fatalf("club's home holds the project here, so it must not be denied: %v", s.Sandbox.Filesystem.DenyRead)
	}
}

func setupWarnings(lines []string, want string) int {
	n := 0
	for _, l := range lines {
		if strings.HasPrefix(l, "warn setup:") && strings.Contains(l, want) {
			n++
		}
	}
	return n
}

func TestAnOldClaudeRunsSetupAsBeforeAndSaysOnceToUpdate(t *testing.T) {
	w := newFakeWorld(t, "claude")
	t.Setenv("FAKE_VERSION", "2.1.300")
	lines := logLines(t)
	c := &harness.Client{Name: harness.Claude, Bin: w.bin}
	scaffoldOnce(t, c, t.TempDir())
	scaffoldOnce(t, c, t.TempDir())
	for _, r := range w.runs(t) {
		if !slices.Contains(r.args, "--dangerously-skip-permissions") || r.has("--settings", "") {
			t.Fatalf("an old claude should run setup as before: %q", r.args)
		}
		checkScrubbedEnv(t, r, "ANTHROPIC_API_KEY=claude-key")
	}
	if n := setupWarnings(lines(), "For your security, update it: `claude update`"); n != 1 {
		t.Fatalf("want the update hint once, got %d: %v", n, lines())
	}
}

func TestASandboxThatCannotStartRunsSetupAsBeforeAndSaysWhyOnce(t *testing.T) {
	w := newFakeWorld(t, "claude")
	t.Setenv("FAKE_NO_SANDBOX", "1")
	lines := logLines(t)
	c := &harness.Client{Name: harness.Claude, Bin: w.bin}
	scaffoldOnce(t, c, t.TempDir())
	scaffoldOnce(t, c, t.TempDir())
	runs := w.runs(t)
	if len(runs) != 4 {
		t.Fatalf("want a sandboxed try and a plain run per setup, got %d runs", len(runs))
	}
	plain := 0
	for _, r := range runs {
		if slices.Contains(r.args, "--dangerously-skip-permissions") {
			plain++
		}
	}
	if plain != 2 {
		t.Fatalf("want two plain runs after the sandbox failed, got %d", plain)
	}
	if n := setupWarnings(lines(), "install bubblewrap"); n != 1 {
		t.Fatalf("want the reason once, got %d: %v", n, lines())
	}
}

func TestGrokSetupUsesAProjectProfileAndPutsTheProjectBack(t *testing.T) {
	w := newFakeWorld(t, "grok")
	c := &harness.Client{Name: harness.Grok, Bin: w.bin}

	empty := t.TempDir()
	scaffoldOnce(t, c, empty)
	r := w.runs(t)[0]
	if !r.has("--sandbox", "club-setup") || !strings.Contains(r.grokProfile, "[profiles.club-setup]") ||
		!strings.Contains(r.grokProfile, filepath.Join(w.home, ".ssh")) || !strings.Contains(r.grokProfile, "restrict_network = false") {
		t.Fatalf("grok ran with %q and profile:\n%s", r.args, r.grokProfile)
	}
	if _, err := os.Lstat(filepath.Join(empty, ".grok")); !os.IsNotExist(err) {
		t.Fatalf("the .grok folder club made was left behind: %v", err)
	}

	own := t.TempDir()
	mine := "[profiles.mine]\nextends = \"strict\"\n"
	if err := os.MkdirAll(filepath.Join(own, ".grok"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(own, ".grok", "sandbox.toml"), []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	scaffoldOnce(t, c, own)
	if b, _ := os.ReadFile(filepath.Join(own, ".grok", "sandbox.toml")); string(b) != mine {
		t.Fatalf("the project's own grok profile was not put back exactly: %q", b)
	}
}

func TestGrokSetupPutsTheProjectBackWhenTheRunFails(t *testing.T) {
	w := newFakeWorld(t, "grok")
	if err := os.WriteFile(w.bin, []byte("#!/bin/sh\ncase \"$1\" in whoami) echo logged in; exit 0;; esac\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := conductor.HarnessScaffolder(&harness.Client{Name: harness.Grok, Bin: w.bin})(context.Background(), dir, "x", nil); err == nil {
		t.Fatal("want the failed run's error")
	}
	if _, err := os.Lstat(filepath.Join(dir, ".grok")); !os.IsNotExist(err) {
		t.Fatalf("a failed grok run left club's profile behind: %v", err)
	}
}

func TestASandboxThatFailsMidRunFailsSetupInsteadOfRerunning(t *testing.T) {
	w := newFakeWorld(t, "claude")
	t.Setenv("FAKE_REFUSE", "1")
	err := conductor.HarnessScaffolder(&harness.Client{Name: harness.Claude, Bin: w.bin})(context.Background(), t.TempDir(), "x", nil)
	if err == nil || !strings.Contains(err.Error(), "stopped working partway through setup") {
		t.Fatalf("want setup to fail with a plain reason, got %v", err)
	}
	if runs := w.runs(t); len(runs) != 1 {
		t.Fatalf("a sandbox that broke mid-run must not be rerun: %d runs", len(runs))
	}
}

func TestNoUserNamespacesMeansSetupRunsWithoutTheSandboxDecidedUpFront(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the namespace check is Linux-only")
	}
	for _, name := range []string{"claude", "grok"} {
		w := newFakeWorld(t, name)
		t.Setenv("FAKE_NO_USERNS", "1")
		lines := logLines(t)
		c := &harness.Client{Name: harness.Name(name), Bin: w.bin}
		scaffoldOnce(t, c, t.TempDir())
		scaffoldOnce(t, c, t.TempDir())
		runs := w.runs(t)
		if len(runs) != 2 {
			t.Fatalf("%s: want one unsandboxed run per setup, got %d", name, len(runs))
		}
		for _, r := range runs {
			if r.has("--settings", "") || r.has("--sandbox", "") {
				t.Fatalf("%s ran sandboxed after the check failed: %q", name, r.args)
			}
		}
		if n := setupWarnings(lines(), "allow unprivileged user namespaces"); n != 1 {
			t.Fatalf("%s: want the reason once, got %d: %v", name, n, lines())
		}
	}
}

func TestAGrokSandboxThatCannotStartRunsSetupAsBeforeAndSaysWhyOnce(t *testing.T) {
	w := newFakeWorld(t, "grok")
	t.Setenv("FAKE_NO_SANDBOX", "1")
	lines := logLines(t)
	c := &harness.Client{Name: harness.Grok, Bin: w.bin}
	dir := t.TempDir()
	scaffoldOnce(t, c, dir)
	scaffoldOnce(t, c, t.TempDir())
	plain := 0
	for _, r := range w.runs(t) {
		if !r.has("--sandbox", "") {
			plain++
		}
	}
	if plain != 2 {
		t.Fatalf("want two plain grok runs after its sandbox failed, got %d", plain)
	}
	if n := setupWarnings(lines(), "Install bubblewrap"); n != 1 {
		t.Fatalf("want the reason once, got %d: %v", n, lines())
	}
	if _, err := os.Lstat(filepath.Join(dir, ".grok")); !os.IsNotExist(err) {
		t.Fatalf("club's grok profile was left behind: %v", err)
	}
}

func TestCodexSetupUsesAProfileWithTheDenyList(t *testing.T) {
	w := newFakeWorld(t, "codex")
	t.Setenv("FAKE_VERSION", "0.179.0")
	lines := logLines(t)
	scaffoldOnce(t, &harness.Client{Name: harness.Codex, Bin: w.bin}, t.TempDir())
	runs := w.runs(t)
	if len(runs) != 1 {
		t.Fatalf("want one codex run, got %d", len(runs))
	}
	r := runs[0]
	joined := strings.Join(r.args, " ")
	for _, want := range []string{`default_permissions="club_setup"`, `extends=":workspace"`, "network.enabled=true",
		filepath.Join(w.home, ".ssh"), w.clubHome, `approval_policy="never"`} {
		if !strings.Contains(joined, want) {
			t.Fatalf("codex setup args missing %q: %q", want, r.args)
		}
	}
	if slices.Contains(r.args, "--sandbox") || strings.Contains(joined, "dangerously") {
		t.Fatalf("codex setup must use only the profile: %q", r.args)
	}
	if b, _ := os.ReadFile(filepath.Join(w.log, "precheck")); !strings.Contains(string(b), "sandbox -P club_setup") {
		t.Fatalf("no sandbox pre-check before the run: %q", b)
	}
	if !strings.Contains(r.env, "OPENAI_API_KEY=other-agents-key") || strings.Contains(r.env, "CLUB_MEMBER_SECRET=") ||
		strings.Contains(r.env, "ANTHROPIC_API_KEY=") {
		t.Fatalf("codex env not scrubbed right:\n%s", r.env)
	}
	if n := setupWarnings(lines(), ""); n != 0 {
		t.Fatalf("no warning expected: %v", lines())
	}
}

func TestACodexSandboxThatCannotStartRunsSetupWithoutOneAndSaysWhyOnce(t *testing.T) {
	w := newFakeWorld(t, "codex")
	t.Setenv("FAKE_VERSION", "0.179.0")
	t.Setenv("FAKE_NO_SANDBOX", "1")
	lines := logLines(t)
	c := &harness.Client{Name: harness.Codex, Bin: w.bin}
	scaffoldOnce(t, c, t.TempDir())
	scaffoldOnce(t, c, t.TempDir())
	runs := w.runs(t)
	if len(runs) != 2 {
		t.Fatalf("want one run per setup and no retries, got %d", len(runs))
	}
	for _, r := range runs {
		if !slices.Contains(r.args, "--dangerously-bypass-approvals-and-sandbox") {
			t.Fatalf("want the unsandboxed form after the pre-check failed: %q", r.args)
		}
	}
	if n := setupWarnings(lines(), "runs without a sandbox"); n != 1 {
		t.Fatalf("want the reason once, got %d: %v", n, lines())
	}
	if n := setupWarnings(lines(), "No permissions to create a new namespace"); n != 1 {
		t.Fatalf("the line must quote Codex's reason: %v", lines())
	}
}

func TestAFailedCodexSetupIsNotRetriedWithoutTheSandbox(t *testing.T) {
	w := newFakeWorld(t, "codex")
	t.Setenv("FAKE_VERSION", "0.179.0")
	t.Setenv("FAKE_FAIL", "1")
	dir := t.TempDir()
	if err := conductor.HarnessScaffolder(&harness.Client{Name: harness.Codex, Bin: w.bin})(context.Background(), dir, "x", nil); err == nil {
		t.Fatal("want the failed run's error")
	}
	runs := w.runs(t)
	if len(runs) != 1 || strings.Contains(strings.Join(runs[0].args, " "), "dangerously") {
		t.Fatalf("a failed sandboxed run must not be rerun: %d runs", len(runs))
	}
}

func TestAnOldCodexRunsSetupAsBeforeAndSaysOnceToUpdate(t *testing.T) {
	w := newFakeWorld(t, "codex")
	t.Setenv("FAKE_VERSION", "0.130.0")
	lines := logLines(t)
	c := &harness.Client{Name: harness.Codex, Bin: w.bin}
	scaffoldOnce(t, c, t.TempDir())
	scaffoldOnce(t, c, t.TempDir())
	for _, r := range w.runs(t) {
		if !r.has("--sandbox", "workspace-write") || strings.Contains(strings.Join(r.args, " "), "default_permissions") {
			t.Fatalf("an old codex should run setup as before: %q", r.args)
		}
	}
	if n := setupWarnings(lines(), "For your security, update it: `codex update`"); n != 1 {
		t.Fatalf("want the update hint once, got %d: %v", n, lines())
	}
}
