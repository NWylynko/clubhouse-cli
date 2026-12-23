package sandbox_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

func TestDockerInTheSandboxKeepsItsContextAndPluginsButNotTheRegistryLogins(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("club doesn't sandbox on Windows")
	}
	home, club := t.TempDir(), t.TempDir()
	t.Setenv("DOCKER_CONFIG", "")
	real := filepath.Join(home, ".docker")
	for _, d := range []string{"contexts/meta/x", "cli-plugins", "run", "buildx"} {
		if err := os.MkdirAll(filepath.Join(real, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := `{"auths":{"ghcr.io":{"auth":"c2VjcmV0"}},"credsStore":"desktop","credHelpers":{"gcr.io":"gcloud"},"currentContext":"desktop-linux","cliPluginsExtraDirs":["/Applications/Docker.app/Contents/Resources/cli-plugins"]}`
	if err := os.WriteFile(filepath.Join(real, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := sandbox.DevDocker(home, club)
	if err != nil || dir == "" {
		t.Fatalf("DevDocker = %q, %v", dir, err)
	}
	var got map[string]json.RawMessage
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || json.Unmarshal(b, &got) != nil {
		t.Fatalf("the sandbox's docker config is unreadable: %v %s", err, b)
	}
	for _, k := range []string{"auths", "credsStore", "credHelpers"} {
		if _, ok := got[k]; ok {
			t.Errorf("the sandbox's docker config still has %s: %s", k, b)
		}
	}
	for _, k := range []string{"currentContext", "cliPluginsExtraDirs"} {
		if _, ok := got[k]; !ok {
			t.Errorf("the sandbox's docker config lost %s, which docker compose needs: %s", k, b)
		}
	}
	for _, d := range []string{"contexts", "cli-plugins", "run"} {
		if target, err := os.Readlink(filepath.Join(dir, d)); err != nil || target != filepath.Join(real, d) {
			t.Errorf("%s isn't linked from the real docker folder: %q %v", d, target, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "buildx")); err == nil {
		t.Errorf("buildx is linked, so a build would write the member's own buildx state")
	}

	fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: club, WorkDir: t.TempDir(), Docker: dir})
	deny := paths(fs.DenyRead)
	if !slices.Contains(deny, filepath.Join(real, "config.json")) {
		t.Errorf("the real docker config.json is readable: deny %q", deny)
	}
	if slices.Contains(deny, real) {
		t.Errorf("all of ~/.docker is hidden, so docker can't find its context or socket: deny %q", deny)
	}
	if !slices.Contains(paths(fs.AllowRead), dir) || !slices.Contains(paths(fs.AllowWrite), dir) {
		t.Errorf("the sandbox's docker folder sits in club's home and must be readable and writable: read %q write %q", paths(fs.AllowRead), paths(fs.AllowWrite))
	}
}

func TestWithoutADockerConfigDockerGetsClubsOwnEmptyOne(t *testing.T) {
	for _, folder := range []bool{false, true} {
		t.Setenv("DOCKER_CONFIG", "")
		home := t.TempDir()
		real := filepath.Join(home, ".docker")
		if folder {
			if err := os.MkdirAll(filepath.Join(real, "contexts"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		dir, err := sandbox.DevDocker(home, t.TempDir())
		if err != nil || dir == "" {
			t.Fatalf("~/.docker exists: %v: DevDocker = %q, %v, want a folder docker can write its build state to", folder, dir, err)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "config.json")); err != nil || strings.TrimSpace(string(b)) != "{}" {
			t.Errorf("config.json = %q, %v, want an empty one", b, err)
		}
		if _, err := os.Readlink(filepath.Join(dir, "contexts")); (err == nil) != folder {
			t.Errorf("~/.docker exists: %v: the member's contexts are linked: %v", folder, err == nil)
		}
		if _, err := os.Stat(real); !folder && err == nil {
			t.Error("club made ~/.docker in the member's home")
		}
	}
}

func TestPythonInstallsWhereItWouldOutsideTheSandbox(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("club doesn't sandbox on Windows")
	}
	bin, home := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/bin"+string(os.PathListSeparator)+"/usr/bin")
	ran := filepath.Join(bin, "ran")
	own, user := filepath.Join(home, "py", "site-packages"), filepath.Join(home, ".local", "lib", "python3.12", "site-packages")
	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}

	work := t.TempDir()
	writeStub(t, bin, "python3", `touch `+ran+`; echo '{"write":["`+own+`","/nonexistent"]}'`)
	if got := sandbox.DevToolchain(context.Background(), home, work); len(got) != 0 {
		t.Fatalf("a project with no Python files got %q", got)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatalf("python3 ran for a project with no Python files")
	}

	if err := os.WriteFile(filepath.Join(work, "requirements.txt"), []byte("flask\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sandbox.DevToolchain(context.Background(), home, work); !slices.Equal(got, []string{own}) {
		t.Fatalf("an interpreter the member can write to: got %q, want %q", got, []string{own})
	}

	writeStub(t, bin, "python3", `echo '{"make":["`+user+`"]}'`)
	if got := sandbox.DevToolchain(context.Background(), home, work); !slices.Equal(got, []string{user}) {
		t.Fatalf("a read-only interpreter, where pip falls back to the user folder: got %q, want %q", got, []string{user})
	}
	if _, err := os.Stat(user); err != nil {
		t.Fatalf("pip's user folder should be made, as pip would: %v", err)
	}
}

func TestRubyInstallsGemsWhereItWouldOutsideTheSandbox(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("club doesn't sandbox on Windows")
	}
	bin, home, work := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/bin"+string(os.PathListSeparator)+"/usr/bin")
	gems, gemBin := filepath.Join(home, ".rbenv", "versions", "3.3.0", "lib", "ruby", "gems", "3.3.0"), filepath.Join(home, ".rbenv", "versions", "3.3.0", "bin")
	for _, d := range []string{gems, gemBin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeStub(t, bin, "ruby", `echo `+gems+`; echo `+gemBin+`; echo `+filepath.Join(home, ".gem", "ruby", "3.3.0"))
	if err := os.WriteFile(filepath.Join(work, "Gemfile"), []byte("source 'https://rubygems.org'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sandbox.DevToolchain(context.Background(), home, work); !slices.Equal(got, []string{gems, gemBin}) {
		t.Fatalf("got %q, want the gem folders that exist %q", got, []string{gems, gemBin})
	}
	if err := os.MkdirAll(filepath.Join(home, ".rbenv", "shims"), 0o755); err != nil {
		t.Fatal(err)
	}
	fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: t.TempDir(), WorkDir: work, Toolchain: []string{gems}})
	for _, want := range []string{gems, filepath.Join(home, ".rbenv", "shims")} {
		if !slices.Contains(paths(fs.AllowWrite), want) {
			t.Errorf("%s isn't writable: %q", want, paths(fs.AllowWrite))
		}
	}
}

func TestWranglerAndExpoKeepTheirFoldersButNotTheirLogins(t *testing.T) {
	home, club, work := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "package.json"), []byte(`{"devDependencies":{"wrangler":"^4"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: club, WorkDir: work})
	wrangler := filepath.Join(home, ".config", ".wrangler")
	if !slices.Contains(paths(fs.AllowWrite), wrangler) {
		t.Errorf("wrangler dev writes its logs to %s: write %q", wrangler, paths(fs.AllowWrite))
	}
	if slices.Contains(paths(fs.AllowWrite), filepath.Join(home, ".expo")) {
		t.Errorf("~/.expo is writable; Expo gets its own home in the sandbox")
	}
	for _, rel := range []string{".config/.wrangler/config", ".expo/state.json"} {
		if !slices.Contains(paths(fs.DenyRead), filepath.Join(home, rel)) {
			t.Errorf("~/%s holds a login and is readable: %q", rel, paths(fs.DenyRead))
		}
	}
	if slices.Contains(paths(fs.AllowWrite), filepath.Join(home, ".config")) {
		t.Errorf("all of ~/.config is writable")
	}
}

func realPython(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("club doesn't sandbox on Windows")
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	return py
}

func TestThePythonProbeDoesNotRunTheProjectsOwnModules(t *testing.T) {
	realPython(t)
	work, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	files := map[string]string{
		"requirements.txt": "six\n",
		"json.py":          "open(" + strconv.Quote(ran) + ", 'w').close()\n",
		"os.py":            "open(" + strconv.Quote(ran) + ", 'w').close()\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(work, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sandbox.DevToolchain(context.Background(), t.TempDir(), work)
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("the probe, which runs outside the sandbox, ran the project's own json.py")
	}
}

// fakePython puts a python3 first on PATH that runs the probe with the real
// interpreter, its prefix and install paths replaced by layout's.
func fakePython(t *testing.T, layout map[string]any) {
	t.Helper()
	py := realPython(t)
	bin := t.TempDir()
	b, err := json.Marshal(layout)
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(bin, "layout.json")
	if err := os.WriteFile(cfg, b, 0o644); err != nil {
		t.Fatal(err)
	}
	wrapper := `import json, sys, sysconfig
cfg = json.load(open(sys.argv[2]))
sys.prefix = sys.base_prefix = cfg["prefix"]
sysconfig.get_path = lambda name, scheme=None, *a, **k: cfg["paths"][(scheme or "default") + ":" + name]
real = sysconfig.get_config_var
sysconfig.get_config_var = lambda n: cfg["userbase"] if n == "userbase" else real(n)
exec(sys.argv[1])
`
	writeStub(t, bin, "python3", `exec `+py+` -c '`+wrapper+`' "$2" `+cfg)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func pythonLayout(prefix, stdlib, purelib, scripts, userbase, userSite, userScripts string) map[string]any {
	paths := map[string]string{"default:stdlib": stdlib, "default:purelib": purelib, "default:platlib": purelib, "default:scripts": scripts}
	for _, s := range []string{"posix_user", "osx_framework_user"} {
		paths[s+":purelib"], paths[s+":platlib"], paths[s+":scripts"] = userSite, userSite, userScripts
	}
	return map[string]any{"prefix": prefix, "userbase": userbase, "paths": paths}
}

func TestASystemManagedPythonGetsNothingWritable(t *testing.T) {
	root, home, work := t.TempDir(), t.TempDir(), t.TempDir()
	stdlib, site, scripts := filepath.Join(root, "lib"), filepath.Join(root, "site"), filepath.Join(root, "bin")
	for _, d := range []string{stdlib, site, scripts} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(stdlib, "EXTERNALLY-MANAGED"), []byte("[externally-managed]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "requirements.txt"), []byte("six\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakePython(t, pythonLayout(root, stdlib, site, scripts, filepath.Join(home, ".local"), filepath.Join(home, "usersite"), filepath.Join(home, "userbin")))
	if got := sandbox.DevToolchain(context.Background(), home, work); len(got) != 0 {
		t.Fatalf("a Python managed by the system (Homebrew's scripts folder is /opt/homebrew/bin) got %q", got)
	}
}

func TestASystemWideScriptsFolderIsLeftOutButPipsUserBinIsNot(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	path := os.Getenv("PATH")
	t.Setenv("HOME", home)
	site, scripts := filepath.Join(home, "site"), filepath.Join(home, "bin")
	userSite, userScripts := filepath.Join(home, ".local", "lib", "python3.12", "site-packages"), filepath.Join(home, ".local", "bin")
	for _, d := range []string{site, scripts} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(work, "requirements.txt"), []byte("six\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakePython(t, pythonLayout("/usr/local", t.TempDir(), site, scripts, filepath.Join(home, ".local"), userSite, userScripts))
	got := sandbox.DevToolchain(context.Background(), home, work)
	if want := []string{userSite, userScripts, site}; !slices.Equal(got, want) {
		t.Fatalf("a Python installed in /usr/local: got %q, want %q (pip's user folder with ~/.local/bin, and not /usr/local/bin)", got, want)
	}

	own := filepath.Join(home, ".pyenv", "versions", "3.12.1")
	t.Setenv("PATH", path)
	fakePython(t, pythonLayout(own, t.TempDir(), site, scripts, filepath.Join(home, "Library", "Python", "3.12"), userSite, userScripts))
	got = sandbox.DevToolchain(context.Background(), home, work)
	if want := []string{userSite, userScripts, site, scripts}; !slices.Equal(got, want) {
		t.Fatalf("a Python with its own folders: got %q, want %q", got, want)
	}
}
