package conductor_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/contracts"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func TestContractsOnARepoSeededSessionLandOnTopOfTheirHistoryAndKeepTheirAgentsFile(t *testing.T) {
	ctx := context.Background()
	id := sbGit.Identity{Name: "tester", Email: "tester@example.invalid"}
	git := func(dir string, args ...string) string {
		out, err := (&sbGit.Cmd{Dir: dir, Env: id.EnvVars()}).Output(ctx, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(out)
	}
	src := t.TempDir()
	git(src, "init", "-q", "-b", "main")
	mine := "# My project\n\nUse pnpm.\n"
	for rel, body := range map[string]string{"AGENTS.md": mine, "CLAUDE.md": "Be terse.\n", "index.js": "x\n"} {
		if err := os.WriteFile(filepath.Join(src, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(src, "add", "-A")
	git(src, "commit", "-q", "-m", "their work")
	tip := git(src, "rev-parse", "HEAD")

	root := t.TempDir()
	host, err := canonical.CreateFromRepo(ctx, filepath.Join(root, canonical.BareDir), filepath.Join(root, canonical.WorkDir), "abc123", src, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := conductor.WriteContracts(ctx, host, sbGit.SessionIdentity("club", "abc123")); err != nil {
		t.Fatal(err)
	}
	if parent := git(host.Bare, "rev-parse", "main^"); parent != tip {
		t.Fatalf("the contracts commit sits directly on their tip %s, its parent is %s", tip, parent)
	}
	agents := git(host.Bare, "show", "main:AGENTS.md")
	if !strings.HasPrefix(agents, mine+"\n"+contracts.SectionBegin) || !strings.Contains(agents, contracts.ProtocolMarker) {
		t.Fatalf("AGENTS.md on main keeps theirs and adds the club section:\n%s", agents)
	}
	if claude := git(host.Bare, "show", "main:CLAUDE.md"); !strings.HasPrefix(claude, "Be terse.\n\n"+contracts.SectionBegin) {
		t.Fatalf("CLAUDE.md on main:\n%s", claude)
	}
	if changed := git(host.Bare, "diff", "--name-only", tip, "main"); changed != "AGENTS.md\nCLAUDE.md" && changed != ".gitignore\nAGENTS.md\nCLAUDE.md" {
		t.Fatalf("the contracts commit only touches club's files, got:\n%s", changed)
	}
}
