package sandbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:embed devrun.mjs
var devRunner []byte

var devSecretPaths = []string{
	"Library/Keychains", ".claude", ".claude.json", ".codex", ".grok", ".expo/state.json",
}

var wranglerLogins = []string{"config", "wrangler-temporary-account.toml"}

var darwinMachLookup = []string{"com.apple.FSEvents", "com.apple.trustd.agent"}

var wranglerFiles = []string{"wrangler.toml", "wrangler.json", "wrangler.jsonc"}

var devShims = []string{".pyenv/shims", ".rbenv/shims", ".asdf/shims", ".local/share/mise/shims"}

// srt's DANGEROUS_FILES and DANGEROUS_DIRECTORIES (sandbox-runtime
// dist/sandbox/sandbox-utils.js at SrtVersion), which it guards only below the
// folder it starts in; devrun.mjs starts it outside the project.
var projectGuarded = []string{
	".gitconfig", ".gitmodules", ".bashrc", ".bash_profile", ".zshrc", ".zprofile", ".profile", ".ripgreprc", ".mcp.json",
	".vscode", ".idea", ".claude/commands", ".claude/agents",
}

var devCachePaths = []string{
	".npm", ".cache", ".yarn", ".bun", ".pnpm-store", ".local/share/pnpm",
	".gem", ".bundle", ".composer", ".cargo/registry", ".cargo/git",
	"Library/Caches", "Library/pnpm",
}

var devMadeCachePaths = map[string][]string{
	"linux":  {".npm", ".cache", ".local/share/pnpm"},
	"darwin": {".npm", "Library/pnpm"},
}

const expoHomeEnv = "__UNSAFE_EXPO_HOME_DIRECTORY"

var clubSecretEnv = []string{"CLUB_MEMBER_SECRET", "CLUB_MIRROR_TOKEN", "CLUB_TELEMETRY_KEY"}

var devScrubbedEnv = append([]string{
	"SSH_AUTH_SOCK", "GH_TOKEN", "GITHUB_TOKEN",
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
}, clubSecretEnv...)

type DevSpec struct {
	GOOS     string
	Home     string
	ClubHome string
	WorkDir  string
	Srt      string
	// Docker is club's copy of the member's Docker config without its
	// registry logins (DevDocker); Toolchain is where the project's Python or
	// Ruby installs packages (DevToolchain).
	Docker    string
	Toolchain []string
	// Expo is the Expo CLI's home inside the sandbox, so it never needs the
	// member's ~/.expo/state.json, which holds their Expo login.
	Expo string
	// Cargo is a cargo home without the member's registry logins (DevCargo).
	Cargo string
	// Poetry is a Poetry config folder without the member's logins (DevPoetry).
	Poetry string
}

func DevPolicy(spec DevSpec) Filesystem {
	fs := Filesystem{DenyRead: []Path{}, AllowRead: []Path{}, AllowWrite: []Path{}, DenyWrite: []Path{}}
	var deny []string
	secrets := devSecrets(spec)
	for _, rel := range devCredentialPaths() {
		deny = append(deny, filepath.Join(spec.Home, filepath.FromSlash(rel)))
	}
	deny = append(deny, secrets...)
	deny = append(deny, filepath.Join(dockerConfigDir(spec.Home), "config.json"))
	deny = append(deny, ClaudeConfigDir(spec.Home), spec.ClubHome)
	fs.DenyRead = bothSpellings(deny)
	fs.AllowRead = bothSpellings([]string{spec.WorkDir, spec.Srt, spec.Docker, spec.Expo, spec.Cargo, spec.Poetry})

	for _, rel := range devMadeCachePaths[spec.GOOS] {
		_ = os.MkdirAll(filepath.Join(spec.Home, rel), 0o755)
	}
	wranglerHome, wranglerAll := wranglerHomes(spec.GOOS, spec.Home)
	if usesPackage(spec.WorkDir, "wrangler") || hasAny(spec.WorkDir, wranglerFiles) {
		_ = os.MkdirAll(wranglerHome, 0o755)
	}
	write := append([]string{spec.WorkDir, spec.Docker, spec.Expo, spec.Cargo}, TempDirs(spec.GOOS)...)
	var homes []string
	for _, rel := range slices.Concat(devCachePaths, devShims) {
		homes = append(homes, filepath.Join(spec.Home, filepath.FromSlash(rel)))
	}
	for _, p := range append(homes, wranglerAll...) {
		if isDir(p) {
			write = append(write, p)
		}
	}
	write = append(write, spec.Toolchain...)
	fs.AllowWrite = bothSpellings(write)
	fs.DenyWrite = bothSpellings(existing(append(projectDenies(spec.WorkDir), secrets...)))
	return fs
}

func DevMachLookup(goos string) []string {
	if goos != "darwin" {
		return nil
	}
	return slices.Clone(darwinMachLookup)
}

func devSecrets(spec DevSpec) []string {
	var out []string
	for _, rel := range devSecretPaths {
		out = append(out, filepath.Join(spec.Home, filepath.FromSlash(rel)))
	}
	return append(out, ToolLogins(spec.GOOS, spec.Home)...)
}

func wranglerLoginFiles(goos, home string) []string {
	var out []string
	_, homes := wranglerHomes(goos, home)
	for _, h := range homes {
		for _, name := range wranglerLogins {
			out = append(out, filepath.Join(h, name))
		}
	}
	return out
}

// wranglerHomes mirrors getGlobalConfigPath in wrangler's workers-utils: it
// uses ~/.wrangler when that folder exists (older versions made it), else
// $XDG_CONFIG_HOME/.wrangler, else ~/Library/Preferences/.wrangler on macOS
// and ~/.config/.wrangler elsewhere. all is every folder it could use.
func wranglerHomes(goos, home string) (use string, all []string) {
	legacy := filepath.Join(home, ".wrangler")
	var xdg string
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		xdg = filepath.Join(d, ".wrangler")
	}
	platform := filepath.Join(home, ".config", ".wrangler")
	if goos == "darwin" {
		platform = filepath.Join(home, "Library", "Preferences", ".wrangler")
	}
	all = uniqueClean([]string{legacy, xdg, platform, filepath.Join(home, ".config", ".wrangler")})
	switch {
	case isDir(legacy):
		use = legacy
	case xdg != "":
		use = xdg
	default:
		use = platform
	}
	return use, all
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func devCredentialPaths() []string {
	var out []string
	for _, rel := range credentialPaths {
		if rel != ".docker" {
			out = append(out, rel)
		}
	}
	return out
}

func hasAny(dir string, names []string) bool {
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return true
		}
	}
	return false
}

func projectDenies(work string) []string {
	var out []string
	for _, rel := range projectGuarded {
		out = append(out, filepath.Join(work, filepath.FromSlash(rel)))
	}
	for _, git := range gitDirs(work) {
		out = append(out, filepath.Join(git, "config"), filepath.Join(git, "hooks"))
	}
	return out
}

func gitDirs(work string) []string {
	dot := filepath.Join(work, ".git")
	info, err := os.Stat(dot)
	if err != nil {
		return nil
	}
	if info.IsDir() {
		return []string{dot}
	}
	b, err := os.ReadFile(dot)
	if err != nil {
		return nil
	}
	dir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !ok {
		return nil
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(work, dir)
	}
	dirs := []string{dir}
	if c, err := os.ReadFile(filepath.Join(dir, "commondir")); err == nil {
		common := strings.TrimSpace(string(c))
		if !filepath.IsAbs(common) {
			common = filepath.Join(dir, common)
		}
		dirs = append(dirs, filepath.Clean(common))
	}
	return dirs
}

func existing(paths []string) []string {
	var out []string
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func bothSpellings(paths []string) []Path {
	var out []Path
	seen := map[string]bool{}
	for _, p := range paths {
		if p == "" {
			continue
		}
		for _, v := range []string{filepath.Clean(p), resolved(p)} {
			if !seen[v] {
				seen[v] = true
				out = append(out, lit(v))
			}
		}
	}
	return out
}

func DevEnv(env []string) []string { return withoutEnv(env, devScrubbedEnv) }

func withoutEnv(env, drop []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(drop, k) {
			out = append(out, kv)
		}
	}
	return out
}

func devRunnerFile(clubHome string) string {
	return filepath.Join(filepath.Dir(ToolDir(clubHome)), "devrun.mjs")
}

func writeDevRunner(clubHome string) (string, error) {
	file := devRunnerFile(clubHome)
	if cur, err := os.ReadFile(file); err == nil && bytes.Equal(cur, devRunner) {
		return file, nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".devrun-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after a successful rename
	if _, err := tmp.Write(devRunner); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	return file, os.Rename(tmp.Name(), file)
}

func writeDevPolicy(spec DevSpec) (string, error) {
	sum := sha256.Sum256([]byte(spec.WorkDir))
	file := filepath.Join(spec.ClubHome, "sandbox", "dev", hex.EncodeToString(sum[:8])+".json")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return "", err
	}
	type network struct {
		AllowMachLookup []string `json:"allowMachLookup"`
	}
	policy := struct {
		Network    *network   `json:"network,omitempty"`
		Filesystem Filesystem `json:"filesystem"`
	}{Filesystem: DevPolicy(spec)}
	if m := DevMachLookup(spec.GOOS); len(m) > 0 {
		policy.Network = &network{m}
	}
	return file, writeJSON(file, policy)
}

var srtPackageOverride string

func pinnedPackage(clubHome string) string {
	if srtPackageOverride != "" {
		return srtPackageOverride
	}
	if Verify(clubHome) != nil {
		return ""
	}
	return srtPackage(pinnedBin(ToolDir(clubHome)))
}

func devArgv(spec DevSpec, argv []string) ([]string, error) {
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, err
	}
	runner, err := writeDevRunner(spec.ClubHome)
	if err != nil {
		return nil, err
	}
	policy, err := writeDevPolicy(spec)
	if err != nil {
		return nil, err
	}
	return append([]string{node, runner, spec.Srt, policy, "--"}, argv...), nil
}

func ProbeDev(ctx context.Context, clubHome string) Status {
	pkg := pinnedPackage(clubHome)
	if pkg == "" {
		return Status{Reason: "srt is not installed"}
	}
	st := Status{Srt: pkg}
	dir := filepath.Join(clubHome, "sandbox", "probe")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		st.Reason = err.Error()
		return st
	}
	home, _ := os.UserHomeDir()
	argv, err := devArgv(DevSpec{GOOS: goos(), Home: home, ClubHome: clubHome, WorkDir: dir, Srt: pkg}, []string{"true"})
	if err != nil {
		st.Reason = err.Error()
		return st
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Dir = dir
	cmd.WaitDelay = probeWaitDelay
	if err := cmd.Run(); err != nil {
		msg := strings.TrimPrefix(lastLines(out.String(), 3), "club-srt: ")
		if msg == "" {
			msg = err.Error()
		}
		st.Reason = msg
		return st
	}
	st.Usable = true
	return st
}

func DetectDev(ctx context.Context, clubHome string) Status {
	key := "dev\x00" + clubHome
	detectMu.Lock()
	defer detectMu.Unlock()
	if d, ok := detectCache[key]; ok && (d.st.Usable || time.Since(d.at) < detectRetry) {
		return d.st
	}
	st := ProbeDev(ctx, clubHome)
	detectCache[key] = detected{st: st, at: time.Now()}
	return st
}

func forgetDev(clubHome string) {
	detectMu.Lock()
	defer detectMu.Unlock()
	delete(detectCache, "dev\x00"+clubHome)
}

var devInstallBudget = 30 * time.Second

type devMachine struct {
	mu        sync.Mutex
	installed map[string]bool
	noted     map[string]bool
	reports   map[string]devReport
}

type devReport struct {
	r  Report
	at time.Time
}

var dev = &devMachine{}

func (d *devMachine) report(ctx context.Context, m Machine) Report {
	d.mu.Lock()
	last, ok := d.reports[m.ClubHome]
	d.mu.Unlock()
	if ok && (last.r.Sandboxed() || time.Since(last.at) < detectRetry) {
		return last.r
	}
	r := d.diagnose(ctx, m)
	d.mu.Lock()
	if d.reports == nil {
		d.reports = map[string]devReport{}
	}
	d.reports[m.ClubHome] = devReport{r: r, at: time.Now()}
	d.mu.Unlock()
	return r
}

func (d *devMachine) diagnose(ctx context.Context, m Machine) Report {
	r := Diagnose(ctx, m)
	if r.Case != NotInstalled || !WantsInstall(m) {
		return r
	}
	d.mu.Lock()
	tried := d.installed[m.ClubHome]
	if d.installed == nil {
		d.installed = map[string]bool{}
	}
	d.installed[m.ClubHome] = true
	d.mu.Unlock()
	if tried {
		return r
	}
	ictx, cancel := context.WithTimeout(ctx, devInstallBudget)
	err := Ensure(ictx, m.ClubHome)
	cancel()
	if err != nil {
		r.Problem = "club couldn't install srt (" + installError(err) + ")."
		r.Fix = "club tries again the next time it starts."
		return r
	}
	forgetDev(m.ClubHome)
	return Diagnose(ctx, m)
}

func installError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "the download took too long"
	}
	return err.Error()
}

func (d *devMachine) first(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.noted[key] {
		return false
	}
	if d.noted == nil {
		d.noted = map[string]bool{}
	}
	d.noted[key] = true
	return true
}

func DevCommand(ctx context.Context, clubHome, workDir string, argv, env []string) (outArgv, outEnv []string, note string) {
	plain := withoutEnv(env, clubSecretEnv)
	if Off() || len(argv) == 0 {
		return argv, plain, ""
	}
	r := dev.report(ctx, Here(clubHome))
	if !r.Sandboxed() {
		if r.Quiet() || !dev.first(string(r.Case)) {
			return argv, plain, ""
		}
		return argv, plain, r.Summary()
	}
	home, _ := os.UserHomeDir()
	if abs, err := filepath.Abs(workDir); err == nil {
		workDir = abs
	}
	spec := DevSpec{GOOS: goos(), Home: home, ClubHome: clubHome, WorkDir: workDir, Srt: r.Srt}
	spec.Toolchain = DevToolchain(ctx, home, workDir)
	env = DevEnv(env)
	if expo := filepath.Join(clubHome, "sandbox", "expo"); os.MkdirAll(expo, 0o700) == nil {
		spec.Expo = expo
		env = append(withoutEnv(env, []string{expoHomeEnv}), expoHomeEnv+"="+expo)
	}
	if docker, err := DevDocker(home, clubHome); err == nil && docker != "" {
		spec.Docker = docker
		env = append(withoutEnv(env, []string{"DOCKER_CONFIG"}), "DOCKER_CONFIG="+docker)
	}
	if cargo, err := DevCargo(spec.GOOS, home, clubHome, env); err == nil && cargo != "" {
		spec.Cargo = cargo
		env = append(withoutEnv(env, []string{"CARGO_HOME"}), "CARGO_HOME="+cargo)
	}
	if poetry, err := DevPoetry(spec.GOOS, home, clubHome); err == nil && poetry != "" {
		spec.Poetry = poetry
		env = append(withoutEnv(env, []string{"POETRY_CONFIG_DIR"}), "POETRY_CONFIG_DIR="+poetry)
	}
	wrapped, err := devArgv(spec, argv)
	if err != nil {
		if dev.first("argv\x00" + err.Error()) {
			note = fmt.Sprintf("%s: %v", unsandboxedLine, err)
		}
		return argv, plain, note
	}
	return wrapped, env, ""
}

func DevNote(ctx context.Context, clubHome string) (sandboxed bool, note string) {
	if Off() {
		return false, ""
	}
	r := dev.report(ctx, Here(clubHome))
	if r.Sandboxed() {
		return true, ""
	}
	if dev.first(string(r.Case)) {
		note = r.Summary()
	}
	return false, note
}
