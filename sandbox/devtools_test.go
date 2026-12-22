package sandbox_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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

func TestWithoutADockerConfigThereIsNothingToHide(t *testing.T) {
	t.Setenv("DOCKER_CONFIG", "")
	dir, err := sandbox.DevDocker(t.TempDir(), t.TempDir())
	if dir != "" || err != nil {
		t.Fatalf("DevDocker = %q, %v, want nothing", dir, err)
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
