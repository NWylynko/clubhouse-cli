package starter_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/starter"
)

func TestMissingNamesEveryAbsentTool(t *testing.T) {
	php, _ := starter.Lookup("laravel")
	got := php.Missing(starter.Set{"php": true})
	if strings.Join(got, ",") != "composer" {
		t.Fatalf("missing = %v, want [composer]", got)
	}
	if reason := php.Unavailable(starter.Set{}); !strings.Contains(reason, "php") || !strings.Contains(reason, "not found") {
		t.Fatalf("reason %q does not say what is missing", reason)
	}
	if reason := php.Unavailable(starter.Everything{}); reason != "" {
		t.Fatalf("a managed box has every toolchain, got %q", reason)
	}
}

func TestLocalLooksOnPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bun"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	bun, _ := starter.Lookup("bun-hono")
	if r := bun.Unavailable(starter.Local{}); r != "" {
		t.Fatalf("bun is on PATH, got %q", r)
	}
	node, _ := starter.Lookup("express")
	if r := node.Unavailable(starter.Local{}); r == "" {
		t.Fatal("node is not on PATH, but express was offered")
	}
}
