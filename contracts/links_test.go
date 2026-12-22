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

func sharedContractLayouts() map[string]func(t *testing.T, work string) (file, link string) {
	symlink := func(name, target string) func(t *testing.T, work string) (string, string) {
		return func(t *testing.T, work string) (string, string) {
			other := "AGENTS.md"
			if name == "AGENTS.md" {
				other = "CLAUDE.md"
			}
			if err := os.WriteFile(filepath.Join(work, other), []byte("# ours\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			to := target
			if to == "" {
				to = filepath.Join(work, other)
			}
			if err := os.Symlink(to, filepath.Join(work, name)); err != nil {
				t.Fatal(err)
			}
			return other, name
		}
	}
	return map[string]func(t *testing.T, work string) (string, string){
		"CLAUDE.md relative link to AGENTS.md": symlink("CLAUDE.md", "AGENTS.md"),
		"CLAUDE.md absolute link to AGENTS.md": symlink("CLAUDE.md", ""),
		"AGENTS.md relative link to CLAUDE.md": symlink("AGENTS.md", "CLAUDE.md"),
		"AGENTS.md absolute link to CLAUDE.md": symlink("AGENTS.md", ""),
		"CLAUDE.md hard link to AGENTS.md": func(t *testing.T, work string) (string, string) {
			if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("# ours\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.Join(work, "AGENTS.md"), filepath.Join(work, "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
			return "AGENTS.md", "CLAUDE.md"
		},
	}
}

func checkSharedContract(t *testing.T, work, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(work, file))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.HasPrefix(got, "# ours\n") || !strings.Contains(got, contracts.ProtocolMarker) ||
		strings.Contains(got, contracts.Requires("CLAUDE.md")) || strings.Count(got, "club:begin") != 1 {
		t.Fatalf("the shared file keeps theirs and carries only the protocol:\n%s", got)
	}
	a, err := os.Stat(filepath.Join(work, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := os.Stat(filepath.Join(work, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(a, c) {
		t.Fatal("AGENTS.md and CLAUDE.md are no longer one file")
	}
	return got
}

func TestInstallWritesOnlyTheProtocolWhenAgentsAndClaudeAreOneFile(t *testing.T) {
	for name, layout := range sharedContractLayouts() {
		t.Run(name, func(t *testing.T) {
			for range 10 {
				work := t.TempDir()
				file, link := layout(t, work)
				before, err := os.Lstat(filepath.Join(work, link))
				if err != nil {
					t.Fatal(err)
				}
				if err := contracts.Install(work, "lnk003"); err != nil {
					t.Fatal(err)
				}
				first := checkSharedContract(t, work, file)
				if after, err := os.Lstat(filepath.Join(work, link)); err != nil || after.Mode().Type() != before.Mode().Type() {
					t.Fatalf("%s is no longer the same kind of link", link)
				}
				if err := contracts.Install(work, "lnk003"); err != nil {
					t.Fatal(err)
				}
				if again := checkSharedContract(t, work, file); again != first {
					t.Fatalf("a second install changed the file:\n%s", again)
				}
			}
		})
	}
}

func TestInstallRepairsASharedFileLeftHoldingOnlyTheClaudePointer(t *testing.T) {
	pointer := "# club (Claude)\n\nSession PIN: lnk004\n\n@AGENTS.md\n\nThe session protocol lives there.\n"
	for name, damaged := range map[string]string{
		"theirs plus a pointer section": "# ours\n\n" + contracts.SectionBegin + "\n" + pointer + contracts.SectionEnd + "\n",
		"only the pointer":              pointer,
	} {
		t.Run(name, func(t *testing.T) {
			work := t.TempDir()
			if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte(damaged), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("AGENTS.md", filepath.Join(work, "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
			if err := contracts.Install(work, "lnk004"); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(work, "AGENTS.md"))
			if err != nil {
				t.Fatal(err)
			}
			if got := string(b); !strings.Contains(got, contracts.ProtocolMarker) || strings.Contains(got, "@AGENTS.md") ||
				strings.HasPrefix(damaged, "# ours") != strings.HasPrefix(got, "# ours\n") {
				t.Fatalf("the protocol is back and the pointer gone:\n%s", got)
			}
		})
	}
}
