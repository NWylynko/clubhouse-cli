package conductor_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

var contractPaths = []string{"AGENTS.md", "CLAUDE.md"}

func TestContractsLandOnMainAlongsideTheBrief(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "ctr001", "a nextjs site")
	if err := conductor.WriteContracts(ctx, h, sbGit.SessionIdentity("host", "ctr001")); err != nil {
		t.Fatalf("write contracts: %v", err)
	}
	files := mainFiles(t, h)
	for _, want := range contractPaths {
		if !has(files, want) {
			t.Fatalf("main is missing %s: %v", want, files)
		}
	}
	if body := canonicalMainFile(t, h, "AGENTS.md"); !strings.Contains(body, "a nextjs site") {
		t.Fatalf("AGENTS.md on main does not quote the brief:\n%s", body)
	}
}

func TestWritingContractsTwiceIsOneCommit(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "ctr002", "a nextjs site")
	id := sbGit.SessionIdentity("host", "ctr002")
	if err := conductor.WriteContracts(ctx, h, id); err != nil {
		t.Fatal(err)
	}
	before := mainSHA(t, h)
	if err := conductor.WriteContracts(ctx, h, id); err != nil {
		t.Fatal(err)
	}
	if after := mainSHA(t, h); after != before {
		t.Fatalf("main moved on an unchanged rewrite (%s → %s)", before, after)
	}
}

func TestScaffoldSeesATreeClearedOfClubsOwnFiles(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "clr001", "a nextjs site")
	if err := conductor.WriteContracts(ctx, h, sbGit.SessionIdentity("host", "clr001")); err != nil {
		t.Fatal(err)
	}
	var sawDuringScaffold []string
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "clr001"),
		Agent: func(_ context.Context, dir, prompt string, _ func(string)) error {
			if strings.Contains(prompt, "merge") {
				return nil
			}
			sawDuringScaffold = treeOf(t, dir)
			write(t, dir, "package.json", `{"scripts":{"dev":"next dev"}}`)
			return nil
		},
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	for _, forbidden := range []string{"AGENTS.md", "CLAUDE.md", ".cursor", ".club"} {
		if has(sawDuringScaffold, forbidden) {
			t.Fatalf("the scaffold turn saw %s — a generator refuses a directory holding it: %v",
				forbidden, sawDuringScaffold)
		}
	}
}

func TestNonCollidingContractsAreRestoredWithoutAskingTheAgent(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "res001", "a nextjs site")
	if err := conductor.WriteContracts(ctx, h, sbGit.SessionIdentity("host", "res001")); err != nil {
		t.Fatal(err)
	}
	turns := 0
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "res001"),
		Agent: func(_ context.Context, dir, _ string, _ func(string)) error {
			turns++
			write(t, dir, "package.json", `{"scripts":{"dev":"next dev"}}`)
			return nil
		},
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if turns != 1 {
		t.Fatalf("the agent ran %d turns — nothing collided, so the merge turn is waste", turns)
	}
	files := mainFiles(t, h)
	wants := append([]string{"package.json", ".club/brief.md"}, contractPaths...)
	for _, want := range wants {
		if !has(files, want) {
			t.Fatalf("main is missing %s after the scaffold: %v", want, files)
		}
	}
}

func TestBriefSurvivesAScaffoldThatIgnoresIt(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "brf001", "a nextjs site")
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "brf001"),
		Agent: func(_ context.Context, dir, _ string, _ func(string)) error {
			write(t, dir, "package.json", `{"scripts":{"dev":"next dev"}}`)
			return nil
		},
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if body := canonicalMainFile(t, h, ".club/brief.md"); !strings.Contains(body, "a nextjs site") {
		t.Fatalf("the brief did not survive the scaffold: %q", body)
	}
}

func TestACollidingContractIsHandedToTheAgentToMerge(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "mrg001", "a nextjs site")
	if err := conductor.WriteContracts(ctx, h, sbGit.SessionIdentity("host", "mrg001")); err != nil {
		t.Fatal(err)
	}
	const generated = "# Next.js house style\n\nUse the app router.\n"
	turns := 0
	var mergeSaw string
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "mrg001"),
		Agent: func(_ context.Context, dir, prompt string, _ func(string)) error {
			turns++
			if turns == 1 {
				write(t, dir, "package.json", `{"scripts":{"dev":"next dev"}}`)
				write(t, dir, "AGENTS.md", generated)
				return nil
			}
			mergeSaw = prompt
			ours := findIncoming(t, dir, "AGENTS.md")
			write(t, dir, "AGENTS.md", generated+"\n"+ours)
			return clearIncoming(dir)
		},
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if turns != 2 {
		t.Fatalf("the agent ran %d turns — a collision must reach the merge turn", turns)
	}
	if !strings.Contains(mergeSaw, "AGENTS.md") {
		t.Fatalf("the merge prompt does not name the colliding file:\n%s", mergeSaw)
	}
	body := canonicalMainFile(t, h, "AGENTS.md")
	if !strings.Contains(body, "Use the app router.") {
		t.Fatalf("the generator's own AGENTS.md was clobbered:\n%s", body)
	}
	if !strings.Contains(body, "club sync --intent") {
		t.Fatalf("the merged AGENTS.md lost the sync protocol:\n%s", body)
	}
	for _, p := range mainFiles(t, h) {
		if strings.Contains(p, "incoming") || strings.Contains(p, "-merge") {
			t.Fatalf("the merge holding area was committed to main: %s", p)
		}
	}
}

func TestMergeThatDropsTheSyncProtocolIsRefused(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "grd001", "a nextjs site")
	if err := conductor.WriteContracts(ctx, h, sbGit.SessionIdentity("host", "grd001")); err != nil {
		t.Fatal(err)
	}
	before := mainSHA(t, h)
	turns := 0
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "grd001"),
		Agent: func(_ context.Context, dir, _ string, _ func(string)) error {
			turns++
			if turns == 1 {
				write(t, dir, "package.json", `{"scripts":{"dev":"next dev"}}`)
				write(t, dir, "AGENTS.md", "# mine\n")
				return nil
			}
			write(t, dir, "AGENTS.md", "# mine, and I dropped yours entirely\n")
			return clearIncoming(dir)
		},
	}
	err := s.Tick(ctx)
	if err == nil {
		t.Fatal("a merge that dropped the sync protocol was committed")
	}
	if !strings.Contains(err.Error(), "AGENTS.md") {
		t.Fatalf("the error does not name the file that lost the protocol: %v", err)
	}
	if after := mainSHA(t, h); after != before {
		t.Fatalf("main moved despite the refusal (%s → %s)", before, after)
	}
}

func treeOf(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Name() != ".git" {
			out = append(out, e.Name())
		}
	}
	return out
}

func findIncoming(t *testing.T, dir, name string) string {
	t.Helper()
	var found string
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || found != "" {
			return nil
		}
		if strings.Contains(path, ".git/") || filepath.Base(path) != name {
			return nil
		}
		if rel, _ := filepath.Rel(dir, path); rel == name {
			return nil
		}
		b, readErr := os.ReadFile(path)
		if readErr == nil {
			found = string(b)
		}
		return nil
	})
	if found == "" {
		t.Fatalf("the merge turn was given no copy of %s to merge", name)
	}
	return found
}

func clearIncoming(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() && strings.Contains(e.Name(), "incoming") {
			return os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	return nil
}
