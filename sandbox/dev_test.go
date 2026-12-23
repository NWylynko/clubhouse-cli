package sandbox_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

func TestTheDevSandboxHidesSecretsAndClubButNotTheProject(t *testing.T) {
	home, club := t.TempDir(), t.TempDir()
	work := filepath.Join(club, "sessions", "482913", "work")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	srt := filepath.Join(club, "tools", "srt", sandbox.SrtVersion, "node_modules", "@anthropic-ai", "sandbox-runtime")
	fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: club, WorkDir: work, Srt: srt})
	deny := paths(fs.DenyRead)
	for _, rel := range []string{".ssh", ".aws", ".config/gh", ".npmrc", "Library/Keychains", ".claude", ".claude.json", ".codex", ".grok"} {
		if !slices.Contains(deny, filepath.Join(home, rel)) {
			t.Errorf("~/%s is readable from the dev sandbox: deny %q", rel, deny)
		}
	}
	if !slices.Contains(deny, club) {
		t.Errorf("club's home is readable from the dev sandbox: deny %q", deny)
	}
	if !slices.Contains(paths(fs.AllowRead), srt) {
		t.Errorf("srt's own package (its seccomp helper) must stay readable inside club's home: %q", paths(fs.AllowRead))
	}
	if !slices.Contains(paths(fs.AllowRead), work) || !slices.Contains(paths(fs.AllowWrite), work) {
		t.Errorf("the project itself must stay readable and writable: read %q write %q", paths(fs.AllowRead), paths(fs.AllowWrite))
	}
	for _, w := range paths(fs.AllowWrite) {
		if w == home || w == club || strings.HasPrefix(w, filepath.Join(club, "tools")) || strings.HasPrefix(w, filepath.Join(club, "sandbox")) {
			t.Errorf("the dev sandbox can write %s", w)
		}
	}
}

func TestTheDevSandboxWritesOnlyTheProjectTempAndExistingCaches(t *testing.T) {
	home, club := t.TempDir(), t.TempDir()
	work := filepath.Join(club, "sessions", "482913", "work")
	if err := os.MkdirAll(filepath.Join(home, ".yarn"), 0o755); err != nil {
		t.Fatal(err)
	}
	fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: club, WorkDir: work})
	write := paths(fs.AllowWrite)
	for _, want := range []string{work, "/tmp", filepath.Join(home, ".npm"), filepath.Join(home, ".cache"), filepath.Join(home, ".yarn")} {
		if !slices.Contains(write, want) {
			t.Errorf("the dev sandbox can't write %s: %q", want, write)
		}
	}
	if slices.Contains(write, filepath.Join(home, ".bun")) {
		t.Errorf("a cache folder the member doesn't have was made writable: %q", write)
	}
	for _, made := range []string{".npm", ".cache"} {
		if _, err := os.Stat(filepath.Join(home, made)); err != nil {
			t.Errorf("~/%s should be created so a first install can write its cache: %v", made, err)
		}
	}
}

func TestAFirstPnpmInstallCanMakeItsStore(t *testing.T) {
	for goos, store := range map[string]string{"linux": ".local/share/pnpm", "darwin": "Library/pnpm"} {
		home, club := t.TempDir(), t.TempDir()
		fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: goos, Home: home, ClubHome: club, WorkDir: filepath.Join(club, "work")})
		if !slices.Contains(paths(fs.AllowWrite), filepath.Join(home, store)) {
			t.Errorf("%s: pnpm can't write ~/%s: %q", goos, store, paths(fs.AllowWrite))
		}
		for _, parent := range []string{"", ".local", ".local/share", "Library"} {
			if slices.Contains(paths(fs.AllowWrite), filepath.Join(home, parent)) {
				t.Errorf("%s: all of ~/%s became writable", goos, parent)
			}
		}
	}
}

func TestTheDevSandboxDropsClubsAndLoginSecretsButKeepsAppKeys(t *testing.T) {
	in := []string{
		"PATH=/usr/bin", "CLUB_MEMBER_SECRET=s", "CLUB_MIRROR_TOKEN=m", "CLUB_TELEMETRY_KEY=k",
		"ANTHROPIC_AUTH_TOKEN=a", "CLAUDE_CODE_OAUTH_TOKEN=o", "GH_TOKEN=g", "GITHUB_TOKEN=g",
		"AWS_ACCESS_KEY_ID=a", "AWS_SECRET_ACCESS_KEY=s", "AWS_SESSION_TOKEN=t", "SSH_AUTH_SOCK=/tmp/agent",
		"ANTHROPIC_API_KEY=keep", "OPENAI_API_KEY=keep", "NPM_TOKEN=keep", "NODE_AUTH_TOKEN=keep", "DATABASE_URL=keep",
	}
	got := sandbox.DevEnv(in)
	want := []string{"PATH=/usr/bin", "ANTHROPIC_API_KEY=keep", "OPENAI_API_KEY=keep", "NPM_TOKEN=keep", "NODE_AUTH_TOKEN=keep", "DATABASE_URL=keep"}
	if !slices.Equal(got, want) {
		t.Fatalf("DevEnv = %q, want %q", got, want)
	}
}

// devMachine puts stubs for node, bwrap and rg first on PATH. The node stub
// stands in for devrun.mjs: it checks its arguments and runs the command.
func devMachine(t *testing.T) (bin, clubHome string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("club doesn't sandbox on Windows")
	}
	sandbox.ResetDevForTest()
	t.Cleanup(sandbox.ResetDevForTest)
	t.Cleanup(sandbox.IgnoreContainerForTest())
	bin = t.TempDir()
	writeStub(t, bin, "node", `[ "$1" = --version ] && { echo v22.12.0; exit 0; }
[ -f "$1" ] && [ -d "$2" ] && [ -f "$3" ] && [ "$4" = -- ] || { echo "club-srt: bad arguments $*" >&2; exit 125; }
shift 4; exec "$@"`)
	writeStub(t, bin, "bwrap", "exit 0")
	writeStub(t, bin, "rg", "exit 0")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/bin"+string(os.PathListSeparator)+"/usr/bin")
	t.Setenv("CLUB_SANDBOX", "")
	clubHome = t.TempDir()
	return bin, clubHome
}

func TestTheFirstDevCommandInstallsSrtAndRunsInsideIt(t *testing.T) {
	_, clubHome := devMachine(t)
	newFakeSrt(t, "exit 0")
	work := t.TempDir()
	argv, env, note := sandbox.DevCommand(context.Background(), clubHome, work, []string{"npm", "install"}, []string{"PATH=x", "GH_TOKEN=g"})
	if note != "" {
		t.Fatalf("a sandboxed run should say nothing, said %q", note)
	}
	if err := sandbox.Verify(clubHome); err != nil {
		t.Fatalf("the first dev command should have installed srt: %v", err)
	}
	if len(argv) < 7 || filepath.Base(argv[0]) != "node" || filepath.Base(argv[1]) != "devrun.mjs" || argv[4] != "--" || !slices.Equal(argv[5:], []string{"npm", "install"}) {
		t.Fatalf("argv = %q, want node devrun.mjs <srt> <policy> -- npm install", argv)
	}
	if slices.Contains(env, "GH_TOKEN=g") {
		t.Fatalf("GH_TOKEN reached the project: %q", env)
	}
	var policy struct {
		Filesystem sandbox.Filesystem `json:"filesystem"`
		Network    json.RawMessage    `json:"network"`
	}
	b, err := os.ReadFile(argv[3])
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &policy); err != nil {
		t.Fatal(err)
	}
	if policy.Network != nil {
		t.Fatalf("the policy names a network section, which would cut the dev server off: %s", b)
	}
	if !slices.Contains(paths(policy.Filesystem.AllowWrite), work) {
		t.Fatalf("the policy doesn't let the project write its own folder: %s", b)
	}
	expo := filepath.Join(clubHome, "sandbox", "expo")
	if !slices.Contains(env, "__UNSAFE_EXPO_HOME_DIRECTORY="+expo) || !slices.Contains(paths(policy.Filesystem.AllowWrite), expo) {
		t.Fatalf("Expo should get its own writable home instead of ~/.expo: env %q policy %s", env, b)
	}
}

var (
	memberEnv            = []string{"PATH=/usr/bin", "GH_TOKEN=g", "AWS_ACCESS_KEY_ID=a", "SSH_AUTH_SOCK=/tmp/agent", "CLUB_MEMBER_SECRET=s", "CLUB_MIRROR_TOKEN=m"}
	memberEnvWithoutClub = []string{"PATH=/usr/bin", "GH_TOKEN=g", "AWS_ACCESS_KEY_ID=a", "SSH_AUTH_SOCK=/tmp/agent"}
)

func TestOffAndARememberedNoLeaveTheCommandAsItWasAndInstallNothing(t *testing.T) {
	_, clubHome := devMachine(t)
	r := newFakeSrt(t, "exit 0")
	t.Setenv("CLUB_SANDBOX", "off")
	argv, env, note := sandbox.DevCommand(context.Background(), clubHome, t.TempDir(), []string{"npm", "run", "dev"}, memberEnv)
	if !slices.Equal(argv, []string{"npm", "run", "dev"}) || note != "" {
		t.Fatalf("CLUB_SANDBOX=off: argv %q note %q", argv, note)
	}
	if !slices.Equal(env, memberEnvWithoutClub) {
		t.Fatalf("CLUB_SANDBOX=off: env %q, want the member's own without club's secrets %q", env, memberEnvWithoutClub)
	}
	t.Setenv("CLUB_SANDBOX", "")
	if err := sandbox.Remember(clubHome, sandbox.ChoseOff); err != nil {
		t.Fatal(err)
	}
	argv, _, note = sandbox.DevCommand(context.Background(), clubHome, t.TempDir(), []string{"npm", "run", "dev"}, nil)
	if !slices.Equal(argv, []string{"npm", "run", "dev"}) || note != "" {
		t.Fatalf("remembered off: argv %q note %q", argv, note)
	}
	if r.hits.Load() != 0 {
		t.Fatalf("srt was downloaded although the member turned it off (%d requests)", r.hits.Load())
	}
}

func TestInAContainerTheCommandRunsAsBeforeSilently(t *testing.T) {
	_, clubHome := devMachine(t)
	r := newFakeSrt(t, "exit 0")
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Cleanup(sandbox.SetContainerCheckForTest(true))
	argv, env, note := sandbox.DevCommand(context.Background(), clubHome, t.TempDir(), []string{"npm", "run", "dev"}, memberEnv)
	if !slices.Equal(argv, []string{"npm", "run", "dev"}) || note != "" {
		t.Fatalf("in a container: argv %q note %q", argv, note)
	}
	if !slices.Equal(env, memberEnvWithoutClub) {
		t.Fatalf("in a container: env %q, want the member's own without club's secrets %q", env, memberEnvWithoutClub)
	}
	if r.hits.Load() != 0 {
		t.Fatalf("srt was downloaded in a container (%d requests)", r.hits.Load())
	}
}

func TestAFailedDownloadRunsAsBeforeSaysSoOnceAndIsNotRetriedThisRun(t *testing.T) {
	_, clubHome := devMachine(t)
	r := newFakeSrt(t, "exit 0")
	r.srv.Close()
	argv, _, note := sandbox.DevCommand(context.Background(), clubHome, t.TempDir(), []string{"npm", "install"}, nil)
	if !slices.Equal(argv, []string{"npm", "install"}) {
		t.Fatalf("a failed download should leave the command as it was: %q", argv)
	}
	for _, want := range []string{"run without a sandbox", "couldn't install srt", "tries again the next time it starts"} {
		if !strings.Contains(note, want) {
			t.Errorf("the note should say %q: %q", want, note)
		}
	}
	before := r.hits.Load()
	if _, _, again := sandbox.DevCommand(context.Background(), clubHome, t.TempDir(), []string{"npm", "run", "dev"}, nil); again != "" {
		t.Errorf("the note was repeated: %q", again)
	}
	if r.hits.Load() != before {
		t.Errorf("the download was retried in the same run")
	}
}

func TestASlowDownloadHoldsTheFirstCommandOnlyBriefly(t *testing.T) {
	_, clubHome := devMachine(t)
	r := newFakeSrt(t, "exit 0")
	r.delay = time.Minute
	t.Cleanup(sandbox.SetDevInstallBudgetForTest(300 * time.Millisecond))
	start := time.Now()
	argv, _, note := sandbox.DevCommand(context.Background(), clubHome, t.TempDir(), []string{"npm", "install"}, nil)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("a hung download held the command for %s", d)
	}
	if !slices.Equal(argv, []string{"npm", "install"}) || !strings.Contains(note, "took too long") {
		t.Fatalf("argv %q note %q", argv, note)
	}
}

func TestWithoutBubblewrapItSaysTheOneCommandToRunAndNeverRunsSudo(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("bubblewrap is Linux's")
	}
	bin, clubHome := devMachine(t)
	newFakeSrt(t, "exit 0")
	if err := os.Remove(filepath.Join(bin, "bwrap")); err != nil {
		t.Fatal(err)
	}
	sudo := filepath.Join(t.TempDir(), "sudo-ran")
	writeStub(t, bin, "sudo", "touch "+sudo)
	t.Setenv("PATH", bin)
	_, _, note := sandbox.DevCommand(context.Background(), clubHome, t.TempDir(), []string{"npm", "install"}, nil)
	if !strings.Contains(note, "bubblewrap") || !strings.Contains(note, "install") {
		t.Fatalf("the note should name bubblewrap and how to install it: %q", note)
	}
	if _, err := os.Stat(sudo); err == nil {
		t.Fatal("club ran sudo")
	}
}

func TestTwoInstallsAtOnceBothEndWithTheVerifiedCopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("srt is not installed on Windows")
	}
	newFakeSrt(t, "exit 0")
	clubHome := t.TempDir()
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = sandbox.InstallWithoutTheProcessLockForTest(context.Background(), clubHome)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("concurrent installs: %v", err)
	}
	if err := sandbox.Verify(clubHome); err != nil {
		t.Fatalf("after concurrent installs: %v", err)
	}
}

// Runs only where a real srt is at hand (CLUB_TEST_SRT_PACKAGE: the folder of
// an installed @anthropic-ai/sandbox-runtime at SrtVersion) and bwrap works.
func TestTheRealSandboxHidesAProtectedFileKeepsTheProjectAndTheNetwork(t *testing.T) {
	pkg := os.Getenv("CLUB_TEST_SRT_PACKAGE")
	if pkg == "" {
		t.Skip("CLUB_TEST_SRT_PACKAGE is not set")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	sandbox.ResetDevForTest()
	t.Cleanup(sandbox.ResetDevForTest)
	t.Cleanup(sandbox.IgnoreContainerForTest())
	t.Setenv("CLUB_SANDBOX", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	clubHome := filepath.Join(home, ".club")
	modules := filepath.Join(sandbox.ToolDir(clubHome), "node_modules")
	if err := os.CopyFS(modules, os.DirFS(filepath.Dir(filepath.Dir(pkg)))); err != nil {
		t.Fatal(err)
	}
	inClub := filepath.Join(modules, "@anthropic-ai", "sandbox-runtime")
	t.Cleanup(sandbox.UseSrtPackageForTest(inClub))
	work := filepath.Join(clubHome, "sessions", "482913", "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(home, ".ssh", "id_test")
	if err := os.MkdirAll(filepath.Dir(secret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("dummy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for f, body := range map[string]string{".env": "A=1\n", ".git/config": "[core]\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(work, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before := listDir(t, work)
	if st := sandbox.ProbeDev(context.Background(), clubHome); !st.Usable {
		t.Skipf("srt can't sandbox on this machine: %s", st.Reason)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() //nolint:errcheck
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	run := func(script string, extraEnv ...string) (string, error) {
		argv, env, note := sandbox.DevCommand(context.Background(), clubHome, work, []string{"/bin/sh", "-c", script}, append(os.Environ(), extraEnv...))
		if note != "" || filepath.Base(argv[1]) != "devrun.mjs" {
			t.Fatalf("not sandboxed: %q %q", argv, note)
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir, cmd.Env = work, env
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return out.String(), err
	}
	if out, err := run("cat " + secret); err == nil {
		t.Errorf("the protected file was readable: %s", out)
	}
	if out, err := run("cat .env && echo ok > made.txt"); err != nil || !strings.Contains(out, "A=1") {
		t.Errorf("the project's own files: %v %s", err, out)
	}
	if out, err := run("node -e \"require('net').connect(" + port + ",'127.0.0.1').on('connect',()=>process.exit(0)).on('error',e=>{console.error(e.message);process.exit(1)})\""); err != nil {
		t.Errorf("a plain TCP connection out failed: %v %s", err, out)
	}
	sock := filepath.Join(os.TempDir(), "club-test-"+strconv.Itoa(os.Getpid())+".sock")
	uln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer uln.Close() //nolint:errcheck
	go func() {
		for {
			c, err := uln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	if out, err := run("node -e \"require('net').connect('" + sock + "').on('connect',()=>process.exit(0)).on('error',e=>{console.error(e.message);process.exit(1)})\""); err != nil {
		t.Errorf("a Unix socket connection (docker, tsx, a local database) failed: %v %s", err, out)
	}
	if out, err := run("echo '[core]fsmonitor=evil' >> .git/config"); err == nil {
		t.Errorf("the project's .git/config was writable: %s", out)
	}
	if out, err := run("ls -A1"); err != nil || strings.Join(strings.Fields(out), " ") != strings.Join(append(slices.Clone(before), "made.txt"), " ") {
		t.Errorf("while a command runs, the project holds %q (err %v), want %q", strings.Fields(out), err, append(slices.Clone(before), "made.txt"))
	}
	if got, want := listDir(t, work), append(before, "made.txt"); !slices.Equal(got, want) {
		t.Errorf("the sandbox left files in the project: %q, want %q", got, want)
	}
	if out, err := run("true", "CLUB_SRT_PRINT=1"); err != nil || (runtime.GOOS == "linux" && strings.Contains(out, "--unshare-net")) {
		t.Errorf("the wrap cuts the network off: %v %s", err, out)
	}
}

func TestTheProjectsGitConfigHooksAndExistingAgentFilesAreReadOnlyAndNothingMissingIsGuarded(t *testing.T) {
	home, club := t.TempDir(), t.TempDir()
	work := filepath.Join(club, "sessions", "482913", "work")
	for _, d := range []string{".git/hooks", ".vscode"} {
		if err := os.MkdirAll(filepath.Join(work, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{".git/config", ".bashrc"} {
		if err := os.WriteFile(filepath.Join(work, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := paths(sandbox.DevPolicy(sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: club, WorkDir: work}).DenyWrite)
	for _, rel := range []string{".git/config", ".git/hooks", ".vscode", ".bashrc"} {
		if !slices.Contains(got, filepath.Join(work, rel)) {
			t.Errorf("%s is writable from the dev sandbox: deny %q", rel, got)
		}
	}
	for _, rel := range []string{".mcp.json", ".idea", ".gitconfig"} {
		if slices.Contains(got, filepath.Join(work, rel)) {
			t.Errorf("%s doesn't exist, so denying it would leave a placeholder file in the project: deny %q", rel, got)
		}
	}
}

func TestAWorktreesGitConfigAndHooksAreReadOnlyToo(t *testing.T) {
	home, club := t.TempDir(), t.TempDir()
	work, common := filepath.Join(club, "work"), filepath.Join(club, "main", ".git")
	gitdir := filepath.Join(common, "worktrees", "work")
	for _, d := range []string{work, filepath.Join(common, "hooks"), gitdir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for f, body := range map[string]string{
		filepath.Join(work, ".git"):        "gitdir: " + gitdir + "\n",
		filepath.Join(gitdir, "commondir"): "../..\n",
		filepath.Join(common, "config"):    "",
	} {
		if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := paths(sandbox.DevPolicy(sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: club, WorkDir: work}).DenyWrite)
	for _, want := range []string{filepath.Join(common, "config"), filepath.Join(common, "hooks")} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is writable from the dev sandbox: deny %q", want, got)
		}
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}
