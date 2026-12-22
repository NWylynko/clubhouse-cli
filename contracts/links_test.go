package contracts_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/contracts"
	"github.com/nwylynko/clubhouse-cli/projectfs"
)

func TestInstallDoesNotWriteThroughALinkLeavingTheProject(t *testing.T) {
	work, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "notes.md")
	if err := os.WriteFile(target, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(work, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := contracts.Install(work, "lnk001"); !errors.Is(err, projectfs.ErrRefused) {
		t.Fatalf("want a refusal, got %v", err)
	}
	if b, _ := os.ReadFile(target); string(b) != "mine\n" {
		t.Fatalf("the file outside the project changed: %q", b)
	}
}

func TestInstallWritesThroughALinkToAnotherProjectFile(t *testing.T) {
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "docs", "agents.md"), []byte("# ours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("docs/agents.md", filepath.Join(work, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := contracts.Install(work, "lnk002"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(work, "docs", "agents.md"))
	if err != nil || !strings.Contains(string(b), contracts.ProtocolMarker) || !strings.Contains(string(b), "# ours") {
		t.Fatalf("the linked AGENTS.md did not get the contract: %q, %v", b, err)
	}
}
