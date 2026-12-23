//go:build unix

package devserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAFailedInstallSaysTheSandboxHidTheLoginOnlyWhenItDid(t *testing.T) {
	cases := []struct {
		name      string
		sandboxed bool
		exit      string
		cancel    bool
		want      bool
	}{
		{"failed in the sandbox", true, "1", false, true},
		{"failed without a sandbox", false, "1", false, false},
		{"succeeded", true, "0", false, false},
		{"composer isn't installed", true, "127", false, false},
		{"srt couldn't start", true, "125", false, false},
		{"cancelled", true, "1", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			for k, v := range map[string]string{"HOME": home, "COMPOSER_HOME": "", "XDG_CONFIG_HOME": "", "COMPOSER_AUTH": ""} {
				t.Setenv(k, v)
			}
			login := filepath.Join(home, ".composer", "auth.json")
			if err := os.MkdirAll(filepath.Dir(login), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(login, []byte("dummy-secret"), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			prev := devCommand
			t.Cleanup(func() { devCommand = prev })
			devCommand = func(_ context.Context, _, _ string, argv, env []string) ([]string, []string, string) {
				if c.cancel {
					cancel()
				}
				if c.sandboxed {
					argv = append([]string{"/usr/bin/env"}, argv...)
				}
				return argv, env, ""
			}
			var out strings.Builder
			err := Install(ctx, t.TempDir(), []string{"sh", "-c", "exit " + c.exit + " # composer install"}, &out)
			shown := out.String()
			if strings.Contains(shown, "COMPOSER_AUTH") != c.want {
				t.Errorf("output = %q, want the hint: %v", shown, c.want)
			}
			if err != nil {
				shown += err.Error()
				if strings.Contains(err.Error(), "COMPOSER_AUTH") != c.want {
					t.Errorf("error = %q, want the hint: %v", err, c.want)
				}
			}
			if strings.Contains(shown, "dummy-secret") {
				t.Errorf("the login's contents were printed: %q", shown)
			}
		})
	}
}
