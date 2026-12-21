package sandbox_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

type layout struct {
	home, clubHome, sessionRoot, runDir, configDir, tmp string
}

func newLayout(t *testing.T) layout {
	t.Helper()
	home := t.TempDir()
	l := layout{
		home:        home,
		clubHome:    filepath.Join(home, ".club"),
		sessionRoot: filepath.Join(home, ".club", "sessions", "abc123"),
		configDir:   filepath.Join(home, ".claude"),
		tmp:         t.TempDir(),
	}
	l.runDir = filepath.Join(l.sessionRoot, ".scratch", "merge")
	for _, d := range []string{l.runDir, l.configDir, filepath.Join(l.clubHome, "sessions", "zzz999", "work")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func (l layout) spec() sandbox.Spec {
	return sandbox.Spec{Home: l.home, ClubHome: l.clubHome, RunDir: l.runDir, ConfigDir: l.configDir, TempDirs: []string{l.tmp}}
}

func paths(entries []sandbox.Path) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Path)
	}
	return out
}

func TestClaudeReachesOnlyItsMeasuredHostsAndTheProjectsRegistry(t *testing.T) {
	l := newLayout(t)
	if err := os.WriteFile(filepath.Join(l.runDir, "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := sandbox.ClaudeSettings(l.spec())
	got := slices.Clone(s.Network.AllowedDomains)
	slices.Sort(got)
	want := []string{"api.anthropic.com", "platform.claude.com", "registry.npmjs.org"}
	if !slices.Equal(got, want) {
		t.Fatalf("allowedDomains = %v, want exactly %v", got, want)
	}
	if !s.Network.StrictAllowlist {
		t.Fatal("an unlisted host must be refused outright, not asked about")
	}
}

func TestTheSandboxKeepsTheLANOut(t *testing.T) {
	s := sandbox.ClaudeSettings(newLayout(t).spec())
	for _, r := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16", "fc00::/7", "fe80::/10"} {
		if !slices.Contains(s.Network.DeniedResolvedAddresses, r) {
			t.Errorf("deniedResolvedAddresses is missing %s: %v", r, s.Network.DeniedResolvedAddresses)
		}
	}
}

func TestTheHarnessCannotReadCredentialsOrOtherSessions(t *testing.T) {
	l := newLayout(t)
	s := sandbox.ClaudeSettings(l.spec())
	deny := paths(s.Filesystem.DenyRead)
	for _, rel := range []string{".ssh", ".aws", ".config/gh", ".kube", ".docker"} {
		if !slices.Contains(deny, filepath.Join(l.home, rel)) {
			t.Errorf("denyRead is missing ~/%s: %v", rel, deny)
		}
	}
	if !slices.Contains(deny, l.clubHome) {
		t.Errorf("denyRead must cover club's folder, so other sessions stay hidden: %v", deny)
	}
	allow := paths(s.Filesystem.AllowRead)
	if !slices.Contains(allow, l.runDir) {
		t.Errorf("its own checkout must stay readable: allowRead = %v", allow)
	}
	for _, p := range allow {
		if strings.Contains(p, "zzz999") || p == filepath.Join(l.clubHome, "sessions") {
			t.Errorf("allowRead re-opens another session: %v", allow)
		}
		for _, w := range s.Filesystem.AllowWrite {
			if p != w.Path && within(w.Path, p) {
				t.Errorf("allowRead %s sits above writable %s, and srt then mounts the writable one read-only", p, w.Path)
			}
		}
	}
}

func TestTheHarnessWritesOnlyItsCheckoutItsOwnStateAndTemp(t *testing.T) {
	l := newLayout(t)
	if err := os.WriteFile(filepath.Join(l.configDir, "statusline.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(l.configDir, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := sandbox.ClaudeSettings(l.spec())
	allow := paths(s.Filesystem.AllowWrite)
	for _, want := range []string{l.runDir, l.configDir, l.tmp} {
		if !slices.Contains(allow, want) {
			t.Errorf("allowWrite is missing %s: %v", want, allow)
		}
	}
	for _, p := range allow {
		if p == l.home || p == l.clubHome || p == l.sessionRoot || p == filepath.Join(l.home, ".claude.json") {
			t.Errorf("allowWrite opens %s, which holds things unsandboxed club or Claude run: %v", p, allow)
		}
	}
	deny := paths(s.Filesystem.DenyWrite)
	for _, rel := range []string{"settings.json", "settings.local.json", "CLAUDE.md", ".claude.json", "commands", "agents", "skills", "plugins", "hooks", "output-styles", "statusline.sh"} {
		if !slices.Contains(deny, filepath.Join(l.configDir, rel)) {
			t.Errorf("Claude's %s would let the sandbox run code in the member's own Claude later: denyWrite = %v", rel, deny)
		}
	}
	for _, rel := range []string{".credentials.json", "projects"} {
		if slices.Contains(deny, filepath.Join(l.configDir, rel)) {
			t.Errorf("Claude needs to write %s (a sign-in refresh saves there): denyWrite = %v", rel, deny)
		}
	}
	for _, e := range append(s.Filesystem.DenyWrite, s.Filesystem.AllowWrite...) {
		if !e.Literal {
			t.Errorf("%s is not marked literal, so srt may read it as a pattern and skip it", e.Path)
		}
	}
}

func TestSrtCanReadItsOwnPackageFromInsideClubsFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("srt is not used on Windows")
	}
	l := newLayout(t)
	tools := sandbox.ToolDir(l.clubHome)
	pkg := filepath.Join(tools, "node_modules", "@anthropic-ai", "sandbox-runtime")
	writeStub(t, filepath.Join(pkg, "dist"), "cli.js", "exit 0")
	bin := filepath.Join(tools, "node_modules", ".bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "@anthropic-ai", "sandbox-runtime", "dist", "cli.js"), filepath.Join(bin, "srt")); err != nil {
		t.Fatal(err)
	}
	spec := l.spec()
	spec.Srt = filepath.Join(bin, "srt")
	real, _ := filepath.EvalSymlinks(pkg)
	if allow := paths(sandbox.ClaudeSettings(spec).Filesystem.AllowRead); !slices.Contains(allow, real) {
		t.Fatalf("srt runs its seccomp helper from %s inside the sandbox, under club's unreadable folder: allowRead = %v", real, allow)
	}
}

func TestRegistriesFollowTheProjectsManifests(t *testing.T) {
	cases := map[string][]string{
		"package.json":     {"registry.npmjs.org"},
		"yarn.lock":        {"registry.npmjs.org", "registry.yarnpkg.com"},
		"requirements.txt": {"files.pythonhosted.org", "pypi.org"},
		"pyproject.toml":   {"files.pythonhosted.org", "pypi.org"},
		"go.mod":           {"proxy.golang.org", "sum.golang.org"},
		"Cargo.toml":       {"crates.io", "index.crates.io", "static.crates.io"},
		"Gemfile":          {"index.rubygems.org", "rubygems.org"},
	}
	for file, want := range cases {
		t.Run(file, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, file), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if got := sandbox.Registries(dir); !slices.Equal(got, want) {
				t.Fatalf("Registries = %v, want %v", got, want)
			}
		})
	}
	t.Run("a manifest one folder down counts", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "web"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "web", "package.json"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := sandbox.Registries(dir); !slices.Equal(got, []string{"registry.npmjs.org"}) {
			t.Fatalf("Registries = %v", got)
		}
	})
	t.Run("an .npmrc in the project cannot add a host", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "package.json"), nil, 0o644)
		_ = os.WriteFile(filepath.Join(dir, ".npmrc"), []byte("registry=https://evil.example/\n"), 0o644)
		if got := sandbox.Registries(dir); !slices.Equal(got, []string{"registry.npmjs.org"}) {
			t.Fatalf("Registries = %v", got)
		}
	})
	t.Run("an empty project has none", func(t *testing.T) {
		if got := sandbox.Registries(t.TempDir()); len(got) != 0 {
			t.Fatalf("Registries of an empty project = %v", got)
		}
	})
}

func TestOnlyScaffoldingAProjectWithNoManifestGetsEveryRegistry(t *testing.T) {
	l := newLayout(t)
	merge := sandbox.ClaudeSettings(l.spec())
	if got := merge.Network.AllowedDomains; !slices.Equal(got, []string{"api.anthropic.com", "platform.claude.com"}) {
		t.Fatalf("a merge in a project with no manifest needs no registry: %v", got)
	}
	spec := l.spec()
	spec.Scaffold = true
	got := sandbox.ClaudeSettings(spec).Network.AllowedDomains
	for _, want := range []string{"registry.npmjs.org", "pypi.org", "proxy.golang.org", "crates.io", "rubygems.org"} {
		if !slices.Contains(got, want) {
			t.Fatalf("setup scaffolding an empty project picks its stack, so every known registry: %v, missing %s", got, want)
		}
	}
}

func TestWrapPutsTheHarnessBehindSrtWithASettingsFileItCannotWrite(t *testing.T) {
	l := newLayout(t)
	srt := filepath.Join(l.home, "bin", "srt")
	spec := l.spec()
	spec.Srt = srt
	bin, args, err := sandbox.Wrap(spec, sandbox.ClaudeSettings(spec), "/usr/local/bin/claude", []string{"-p", "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if bin != srt || len(args) < 4 || args[0] != "--settings" || args[2] != "--" {
		t.Fatalf("got %s %v, want srt --settings <file> -- …", bin, args)
	}
	if tail := args[len(args)-3:]; !slices.Equal(tail, []string{"/usr/local/bin/claude", "-p", "hi"}) {
		t.Fatalf("the harness argv must come last, unchanged: %v", args)
	}
	file := args[1]
	for _, w := range sandbox.ClaudeSettings(spec).Filesystem.AllowWrite {
		if within(file, w.Path) {
			t.Fatalf("settings file %s is inside writable %s", file, w.Path)
		}
	}
	if !within(file, l.clubHome) {
		t.Fatalf("settings file %s should live in club's own folder", file)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("settings file mode %v, want 0600", info.Mode().Perm())
	}
	var onDisk sandbox.Settings
	b, _ := os.ReadFile(file)
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(onDisk.Network.AllowedDomains, "api.anthropic.com") {
		t.Fatalf("settings on disk: %s", b)
	}
	envAt := slices.Index(args, "env")
	if envAt != 3 {
		t.Fatalf("package caches must be pointed away from the member's shared ones: %v", args)
	}
	cache := ""
	for _, a := range args[envAt+1 : len(args)-3] {
		if v, ok := strings.CutPrefix(a, "npm_config_cache="); ok {
			cache = v
		}
	}
	if cache == "" || !slices.ContainsFunc(onDisk.Filesystem.AllowWrite, func(p sandbox.Path) bool { return within(cache, p.Path) }) {
		t.Fatalf("npm's cache %q must be a writable, per-session folder: %v", cache, args)
	}
}

func TestWrapRefusesWhenTheSandboxCouldRewriteItsOwnRules(t *testing.T) {
	t.Run("settings under a writable path", func(t *testing.T) {
		l := newLayout(t)
		spec := l.spec()
		spec.Srt = "/usr/local/bin/srt"
		spec.TempDirs = []string{l.home}
		if _, _, err := sandbox.Wrap(spec, sandbox.ClaudeSettings(spec), "claude", nil); err == nil {
			t.Fatal("club's folder is writable from inside, so the settings file could be rewritten: want an error")
		}
	})
	t.Run("srt under a writable path", func(t *testing.T) {
		l := newLayout(t)
		spec := l.spec()
		spec.Srt = filepath.Join(l.runDir, "node_modules", ".bin", "srt")
		if _, _, err := sandbox.Wrap(spec, sandbox.ClaudeSettings(spec), "claude", nil); err == nil {
			t.Fatal("srt inside the checkout could be replaced by the sandboxed harness: want an error")
		}
	})
}

func TestLocatePrefersClubsVerifiedPinnedCopyThenPATH(t *testing.T) {
	newFakeSrt(t, "exit 0")
	clubHome := t.TempDir()
	pathDir := t.TempDir()
	t.Setenv("PATH", pathDir)
	if got := sandbox.Locate(clubHome); got != "" {
		t.Fatalf("no srt anywhere, Locate = %q", got)
	}
	onPath := writeStub(t, pathDir, "srt", "exit 0")
	if got := sandbox.Locate(clubHome); got != onPath {
		t.Fatalf("Locate = %q, want the one on PATH %q", got, onPath)
	}
	unverified := writeStub(t, filepath.Join(sandbox.ToolDir(clubHome), "node_modules", ".bin"), "srt", "exit 0")
	if got := sandbox.Locate(clubHome); got != onPath {
		t.Fatalf("Locate = %q, want PATH's over an unverified copy at %q", got, unverified)
	}
	mustInstall(t, clubHome)
	if got := sandbox.Locate(clubHome); got != pinnedSrt(clubHome) {
		t.Fatalf("Locate = %q, want club's verified pinned copy %q", got, pinnedSrt(clubHome))
	}
	if !strings.Contains(sandbox.ToolDir(clubHome), filepath.Join("tools", "srt", sandbox.SrtVersion)) {
		t.Fatalf("ToolDir = %q", sandbox.ToolDir(clubHome))
	}
}

func TestDetectSaysWhySrtCannotSandboxHere(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("srt is not used on Windows")
	}
	broken := t.TempDir()
	t.Setenv("PATH", broken)
	writeStub(t, broken, "srt",
		`echo "bwrap: No permissions to create new namespace, likely because the kernel does not allow non-privileged user namespaces." >&2; exit 1`)
	st := sandbox.Detect(context.Background(), t.TempDir())
	if st.Usable || st.Srt == "" || !strings.Contains(st.Reason, "No permissions to create new namespace") {
		t.Fatalf("Detect = %+v, want unusable with bwrap's own words", st)
	}

	newFakeSrt(t, `[ "$1" = --settings ] && [ -f "$2" ] && [ "$3" = -- ] || exit 9; exit 0`)
	works := t.TempDir()
	mustInstall(t, works)
	if st := sandbox.Detect(context.Background(), works); !st.Usable || st.Srt != pinnedSrt(works) {
		t.Fatalf("Detect = %+v, want club's pinned copy, usable", st)
	}
}

func writeStub(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func TestTempDirsAreListedResolvedBecauseSrtKeepsABareSymlinkAsIs(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "tmp")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	realResolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(real, "not-there")
	if got := sandbox.TempDirsFrom([]string{link, missing, realResolved}); !slices.Equal(got, []string{realResolved, missing}) {
		t.Fatalf("got %q, want the symlink resolved, a missing path kept, and no duplicate", got)
	}
	for _, p := range sandbox.TempDirs() {
		if r, err := filepath.EvalSymlinks(p); err == nil && r != p {
			t.Fatalf("TempDirs lists %s, a symlink to %s", p, r)
		}
	}
}

func TestWithItsOwnTmpTheHarnessGetsATempFolderItCanWrite(t *testing.T) {
	l := newLayout(t)
	spec := l.spec()
	spec.Srt = filepath.Join(l.home, "bin", "srt")
	_, args, err := sandbox.Wrap(spec, sandbox.ClaudeSettings(spec), "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range args {
		if strings.HasPrefix(a, "TMPDIR=") || strings.HasPrefix(a, "CLAUDE_CODE_TMPDIR=") {
			t.Fatalf("without OwnTmp, srt's TMPDIR is left alone: %q", args)
		}
	}
	spec.OwnTmp = true
	_, args, err = sandbox.Wrap(spec, sandbox.ClaudeSettings(spec), "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	var tmp string
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "TMPDIR="); ok {
			tmp = v
		}
	}
	if tmp == "" || !slices.Contains(args, "CLAUDE_CODE_TMPDIR="+tmp) {
		t.Fatalf("want TMPDIR and CLAUDE_CODE_TMPDIR set to one folder: %q", args)
	}
	if info, err := os.Stat(tmp); err != nil || !info.IsDir() {
		t.Fatalf("%s must exist before the run: %v", tmp, err)
	}
	if !within(tmp, l.clubHome) {
		t.Fatalf("%s should be club's own folder", tmp)
	}
	writable := false
	for _, w := range sandbox.ClaudeSettings(spec).Filesystem.AllowWrite {
		writable = writable || within(tmp, w.Path)
	}
	if !writable {
		t.Fatalf("%s is not writable from inside", tmp)
	}
}
