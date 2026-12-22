package harness_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func TestOutdatedWarning(t *testing.T) {
	ctx := context.Background()
	npm := filepath.Join(t.TempDir(), "lib", "node_modules", "@openai", "codex", "bin", "codex.js")
	cask := filepath.Join(t.TempDir(), "Caskroom", "codex", "0.120.0", "codex")
	cellar := filepath.Join(t.TempDir(), "Cellar", "codex", "0.120.0", "bin", "codex")
	for _, p := range []string{npm, cask, cellar} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linked := filepath.Join(t.TempDir(), "codex")
	if err := os.Symlink(cask, linked); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name         harness.Name
		bin, version string
		want         string
	}{
		{harness.Claude, "claude", "2.1.300", "Claude Code 2.1.300 is too old for club's sandbox, so club's setup agent runs without one. For your security, update it: `claude update`"},
		{harness.Claude, "claude", "2.1.341", ""},
		{harness.Claude, "claude", "2.1.352", ""},
		{harness.Claude, "claude", "", ""},
		{harness.Codex, "codex", "0.138.0", "Codex 0.138.0 is too old for club's sandbox settings, so club's setup agent runs in Codex's older sandbox, which doesn't hide your credential folders such as ~/.ssh. For your security, update it: `codex update`"},
		{harness.Codex, npm, "0.120.0", "Codex 0.120.0 is too old for club's sandbox settings, so club's setup agent runs in Codex's older sandbox, which doesn't hide your credential folders such as ~/.ssh. For your security, update it: `npm install -g @openai/codex@latest`"},
		{harness.Codex, linked, "0.127.0", "Codex 0.127.0 is too old for club's sandbox settings, so club's setup agent runs in Codex's older sandbox, which doesn't hide your credential folders such as ~/.ssh. For your security, update it: `brew upgrade --cask codex`"},
		{harness.Codex, cellar, "0.120.0", "Codex 0.120.0 is too old for club's sandbox settings, so club's setup agent runs in Codex's older sandbox, which doesn't hide your credential folders such as ~/.ssh. For your security, update it: `brew upgrade codex`"},
		{harness.Codex, "codex", "0.139.0", ""},
		{harness.Codex, "codex", "0.179.0", ""},
		{harness.Codex, "codex", "", ""},
		{harness.Grok, "grok", "0.0.1", ""},
	}
	for _, c := range cases {
		restore := harness.StubVersion(c.version)
		got := harness.OutdatedWarning(ctx, c.name, c.bin)
		restore()
		if got != c.want {
			t.Errorf("%s %q at %s:\n got %q\nwant %q", c.name, c.version, c.bin, got, c.want)
		}
	}
}
