package detect_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/detect"
)

func TestBunPHPAndRubyAreDetected(t *testing.T) {
	dir := t.TempDir()
	for bin, version := range map[string]string{"bun": "1.4.5", "php": "PHP 8.4.1 (cli)", "ruby": "ruby 3.3.8"} {
		script := "#!/bin/sh\necho '" + version + "'\n"
		if err := os.WriteFile(filepath.Join(dir, bin), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	got := map[string]string{}
	for _, s := range detect.Probe().Stacks {
		got[s.Runtime] = s.PkgMgr
	}
	for rt, pm := range map[string]string{"bun": "bun", "php": "composer", "ruby": "bundler"} {
		if v, ok := got[rt]; !ok || v != pm {
			t.Errorf("runtime %s: detected=%v pkgMgr=%q, want %q (stacks %v)", rt, ok, v, pm, got)
		}
	}
}
