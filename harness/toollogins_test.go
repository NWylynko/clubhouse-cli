package harness

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestTheAgentsCannotReadPackageManagersOrWranglersLogins(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		for _, n := range []Name{Claude, Codex, Grok} {
			t.Run(goos+" "+string(n), func(t *testing.T) {
				defer StubGOOS(goos)()
				home, xdg := t.TempDir(), t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("XDG_CONFIG_HOME", xdg)
				for _, k := range []string{"XDG_DATA_HOME", "COMPOSER_HOME", "BUNDLE_CONFIG", "BUNDLE_USER_CONFIG", "BUNDLE_USER_HOME", "POETRY_CONFIG_DIR", "UV_CREDENTIALS_DIR"} {
					t.Setenv(k, "")
				}
				cargo := t.TempDir()
				t.Setenv("CARGO_HOME", cargo)
				homes := []string{filepath.Join(home, ".wrangler"), filepath.Join(home, ".config", ".wrangler"), filepath.Join(xdg, ".wrangler")}
				if goos == "darwin" {
					homes = append(homes, filepath.Join(home, "Library", "Preferences", ".wrangler"))
				}
				got := (&Client{Name: n}).denyRead(t.TempDir())
				for _, h := range homes {
					for _, login := range []string{"config", "wrangler-temporary-account.toml"} {
						if !slices.Contains(got, filepath.Join(h, login)) {
							t.Errorf("%s is readable: %q", filepath.Join(h, login), got)
						}
					}
				}
				for _, f := range []string{
					".composer/auth.json", ".config/composer/auth.json", ".cargo/credentials", ".cargo/credentials.toml",
					".gem/credentials", ".local/share/gem/credentials", ".bundle/config",
					".config/pypoetry/auth.toml", ".local/share/uv/credentials/credentials.toml",
				} {
					if !slices.Contains(got, filepath.Join(home, f)) {
						t.Errorf("~/%s is readable: %q", f, got)
					}
				}
				if !slices.Contains(got, filepath.Join(cargo, "credentials")) {
					t.Errorf("$CARGO_HOME/credentials is readable: %q", got)
				}
			})
		}
	}
}

// Poetry stops on a login file it can't open, even for a public package.
func TestAgentsRunPoetryWithoutTheMembersConfigFolder(t *testing.T) {
	if got := cacheEnv("/cache"); !slices.Contains(got, "POETRY_CONFIG_DIR="+filepath.Join("/cache", "poetry")) {
		t.Errorf("env = %q", got)
	}
}
