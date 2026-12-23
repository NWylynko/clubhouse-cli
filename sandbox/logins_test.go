package sandbox_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

func noToolHomes(t *testing.T) {
	t.Helper()
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "COMPOSER_HOME", "CARGO_HOME"} {
		t.Setenv(k, "")
	}
}

func put(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("dummy-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGemComposerAndCargoLoginsAreHiddenAndTheirCachesStayWritable(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			noToolHomes(t)
			home, club := t.TempDir(), t.TempDir()
			data, config, composer, cargo := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			t.Setenv("XDG_CONFIG_HOME", config)
			t.Setenv("COMPOSER_HOME", composer)
			t.Setenv("CARGO_HOME", cargo)
			logins := []string{
				filepath.Join(home, ".gem/credentials"),
				filepath.Join(home, ".local/share/gem/credentials"),
				filepath.Join(data, "gem/credentials"),
				filepath.Join(home, ".composer/auth.json"),
				filepath.Join(home, ".config/composer/auth.json"),
				filepath.Join(config, "composer/auth.json"),
				filepath.Join(composer, "auth.json"),
				filepath.Join(home, ".cargo/credentials.toml"),
				filepath.Join(home, ".cargo/credentials"),
				filepath.Join(cargo, "credentials.toml"),
				filepath.Join(cargo, "credentials"),
			}
			for _, f := range logins {
				put(t, f)
			}
			caches := []string{".gem", ".composer", ".cargo/registry", ".cargo/git"}
			for _, d := range caches {
				if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: goos, Home: home, ClubHome: club, WorkDir: filepath.Join(club, "work")})
			for _, f := range logins {
				if !slices.Contains(paths(fs.DenyRead), f) {
					t.Errorf("%s is readable", f)
				}
				if !slices.Contains(paths(fs.DenyWrite), f) {
					t.Errorf("%s is writable", f)
				}
			}
			for _, d := range caches {
				d = filepath.Join(home, d)
				if !slices.Contains(paths(fs.AllowWrite), d) {
					t.Errorf("the cache %s isn't writable", d)
				}
				for _, denied := range slices.Concat(paths(fs.DenyRead), paths(fs.DenyWrite)) {
					if d == denied || strings.HasPrefix(d, denied+string(filepath.Separator)) {
						t.Errorf("the cache %s is blocked by %s", d, denied)
					}
				}
			}
		})
	}
}

func TestTheLoginHintAppearsOnlyWhenTheToolsHiddenLoginExistsAndNoVariableReplacesIt(t *testing.T) {
	cases := []struct {
		name, file string
		cmd, env   []string
		want       []string
	}{
		{"composer", ".composer/auth.json", []string{"composer", "install"}, nil, []string{"~/.composer/auth.json", "COMPOSER_AUTH"}},
		{"composer, XDG", ".config/composer/auth.json", []string{"sh", "-c", "npm ci && php composer.phar install"}, nil, []string{"~/.config/composer/auth.json", "COMPOSER_AUTH"}},
		{"cargo", ".cargo/credentials.toml", []string{"cargo", "fetch"}, nil, []string{"~/.cargo/credentials.toml", "CARGO_REGISTRIES_<NAME>_TOKEN"}},
		{"older cargo", ".cargo/credentials", []string{"/opt/bin/cargo", "fetch"}, nil, []string{"~/.cargo/credentials ", "CARGO_REGISTRIES_<NAME>_TOKEN"}},
		{"an empty variable", ".composer/auth.json", []string{"composer", "install"}, []string{"COMPOSER_AUTH="}, []string{"COMPOSER_AUTH"}},
		{"no login", "", []string{"composer", "install"}, nil, nil},
		{"another tool", ".composer/auth.json", []string{"npm", "install"}, nil, nil},
		{"only a file name", ".composer/auth.json", []string{"sh", "-c", "cat composer.json"}, nil, nil},
		{"COMPOSER_AUTH set", ".composer/auth.json", []string{"composer", "install"}, []string{"COMPOSER_AUTH={}"}, nil},
		{"a registry token set", ".cargo/credentials.toml", []string{"cargo", "fetch"}, []string{"CARGO_REGISTRIES_ACME_TOKEN=x"}, nil},
		{"crates.io's token doesn't open a private registry", ".cargo/credentials.toml", []string{"cargo", "fetch"}, []string{"CARGO_REGISTRY_TOKEN=x"}, []string{"CARGO_REGISTRIES_<NAME>_TOKEN"}},
		{"gem's login is only for gem push", ".gem/credentials", []string{"bundle", "install"}, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			noToolHomes(t)
			home := t.TempDir()
			t.Setenv("HOME", home)
			if c.file != "" {
				put(t, filepath.Join(home, c.file))
			}
			got := sandbox.HiddenLoginHint(c.cmd, c.env)
			if len(c.want) == 0 && got != "" {
				t.Fatalf("hint = %q, want none", got)
			}
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("hint = %q, want %q in it", got, w)
				}
			}
			if strings.Contains(got, "\n") || strings.Contains(got, "dummy-secret") {
				t.Errorf("the hint must be one line without the login's contents: %q", got)
			}
		})
	}
}

func TestWithARegistryTokenSetCargoGetsAHomeWithoutTheHiddenLoginOnLinux(t *testing.T) {
	token := []string{"CARGO_REGISTRIES_ACME_TOKEN=x"}
	setup := func(t *testing.T, login string) (home, club string) {
		noToolHomes(t)
		home, club = t.TempDir(), t.TempDir()
		put(t, filepath.Join(home, ".cargo/config.toml"))
		put(t, filepath.Join(home, ".cargo/registry/index"))
		if login != "" {
			put(t, filepath.Join(home, ".cargo", login))
		}
		return home, club
	}
	for _, login := range []string{"credentials.toml", "credentials"} {
		home, club := setup(t, login)
		dir, err := sandbox.DevCargo("linux", home, club, token)
		if err != nil || dir == "" {
			t.Fatalf("%s: DevCargo = %q, %v", login, dir, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, login)); err == nil {
			t.Errorf("%s is in cargo's home in the sandbox", login)
		}
		for _, kept := range []string{"config.toml", "registry"} {
			if got, _ := os.Readlink(filepath.Join(dir, kept)); got != filepath.Join(home, ".cargo", kept) {
				t.Errorf("%s links to %q", kept, got)
			}
		}
		fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: club, WorkDir: filepath.Join(club, "work"), Cargo: dir})
		if !slices.Contains(paths(fs.AllowRead), dir) || !slices.Contains(paths(fs.AllowWrite), dir) {
			t.Errorf("cargo can't use its home %s", dir)
		}
	}
	for _, c := range []struct {
		name, goos, login string
		env               []string
	}{
		{"macOS", "darwin", "credentials.toml", token},
		{"no login", "linux", "", token},
		{"no token", "linux", "credentials.toml", nil},
	} {
		home, club := setup(t, c.login)
		if dir, err := sandbox.DevCargo(c.goos, home, club, c.env); dir != "" || err != nil {
			t.Errorf("%s: DevCargo = %q, %v, want the member's own cargo home", c.name, dir, err)
		}
	}
}
