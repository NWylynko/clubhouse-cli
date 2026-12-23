package harness

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestTheSetupAgentCannotReadWranglersLogin(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		for _, n := range []Name{Claude, Codex, Grok} {
			t.Run(goos+" "+string(n), func(t *testing.T) {
				defer StubGOOS(goos)()
				home, xdg := t.TempDir(), t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("XDG_CONFIG_HOME", xdg)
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
			})
		}
	}
}
