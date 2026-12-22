package conductor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/contracts"
)

func TestTheHandoverAcceptsAClaudeFileThatIsTheAgentsFile(t *testing.T) {
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("# ours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("AGENTS.md", filepath.Join(work, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := contracts.Install(work, "hnd001"); err != nil {
		t.Fatal(err)
	}
	held, err := setAside(work)
	if err != nil {
		t.Fatal(err)
	}
	defer held.cleanup()
	if collided, err := held.restore(work); err != nil || len(collided) > 0 {
		t.Fatalf("restore: %v %v", collided, err)
	}
	if err := held.verify(work); err != nil {
		t.Fatalf("a linked CLAUDE.md carries the protocol, not the pointer: %v", err)
	}
}
