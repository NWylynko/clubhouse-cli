package harness_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func harnessDir(t *testing.T, scripts map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

func TestOnlyAGrokBinaryCountsAsGrok(t *testing.T) {
	harnessDir(t, map[string]string{"agent": "exit 0", "cursor-agent": "exit 0"})
	for _, a := range harness.Available() {
		if a.Name == harness.Grok && a.Present {
			t.Fatalf("grok was found as %s — `agent` and `cursor-agent` take Cursor's flags, not grok's", a.Bin)
		}
	}
}
