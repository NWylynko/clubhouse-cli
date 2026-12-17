package contracts_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/contracts"
)

func TestContractNamesTheVerbsThatFindTheSiteAndSetUpLocalDev(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "site01"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	for _, verb := range []string{"club site", "club dev-setup"} {
		if !strings.Contains(body, verb) {
			t.Fatalf("AGENTS.md never mentions `%s`, so an agent has no way to reach it:\n%s", verb, body)
		}
	}
}

func TestContractNeverEmbedsAMachineSpecificDevURL(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "site02"); err != nil {
		t.Fatal(err)
	}
	if body := read(t, dir, "AGENTS.md"); strings.Contains(body, ".club.localhost") {
		t.Fatalf("AGENTS.md embeds a machine-specific dev URL — it must name `club site` instead:\n%s", body)
	}
}

func TestContractSaysTheDevServerReadsPORTAndDefaultsTo3000(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "port01"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	for _, want := range []string{"reads its port from `PORT`", "defaults to 3000", "Number(process.env.PORT) || 3000"} {
		if !strings.Contains(body, want) {
			t.Fatalf("AGENTS.md must say %q — the session's dev server runs on a port club picks:\n%s", want, body)
		}
	}
	for _, banned := range []string{"binds port 3000", "Full stop", "dials 3000"} {
		if strings.Contains(body, banned) {
			t.Fatalf("AGENTS.md still says %q, so an agent hard-codes the port and the session site serves a member's branch:\n%s", banned, body)
		}
	}
}

func TestContractCarriesTheBriefWhenCanonicalHasOne(t *testing.T) {
	dir := t.TempDir()
	writeBrief(t, dir, "reactjs vite with tailwind and zustand")
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := contracts.Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	if !strings.Contains(body, "reactjs vite with tailwind and zustand") {
		t.Fatalf("AGENTS.md does not carry the brief:\n%s", body)
	}
	if strings.Contains(body, "has not been scaffolded") {
		t.Fatalf("AGENTS.md claims an unscaffolded project when package.json exists:\n%s", body)
	}
}

func TestContractSaysTheProjectIsNotScaffoldedYet(t *testing.T) {
	dir := t.TempDir()
	writeBrief(t, dir, "a mobile website for tracking plants")
	if err := contracts.Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	if body := read(t, dir, "AGENTS.md"); !strings.Contains(body, "has not been scaffolded") {
		t.Fatalf("AGENTS.md does not say the project is unscaffolded:\n%s", body)
	}
}

func TestContractIsUnchangedWithoutABrief(t *testing.T) {
	withBrief, plain := t.TempDir(), t.TempDir()
	writeBrief(t, withBrief, "something")
	for _, d := range []string{withBrief, plain} {
		if err := contracts.Install(d, "abc123"); err != nil {
			t.Fatal(err)
		}
	}
	body := read(t, plain, "AGENTS.md")
	if strings.Contains(body, "What we're building") {
		t.Fatalf("AGENTS.md grew a brief section with no brief:\n%s", body)
	}
	if body == read(t, withBrief, "AGENTS.md") {
		t.Fatal("AGENTS.md is identical with and without a brief — the brief is not reaching agents")
	}
}

func TestOneContractIsTheSourceOfTruth(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	agents := read(t, dir, "AGENTS.md")
	if !strings.Contains(agents, contracts.ProtocolMarker) || !strings.Contains(agents, "abc123") {
		t.Fatalf("AGENTS.md missing protocol/pin:\n%s", agents)
	}

	claude := read(t, dir, "CLAUDE.md")
	if !strings.Contains(claude, "@AGENTS.md") {
		t.Fatalf("CLAUDE.md does not reference AGENTS.md:\n%s", claude)
	}
	if strings.Contains(claude, contracts.ProtocolMarker) {
		t.Fatalf("CLAUDE.md restates the protocol instead of pointing at it:\n%s", claude)
	}

	if _, err := os.Stat(filepath.Join(dir, ".cursor", "rules", "club.mdc")); err == nil {
		t.Fatal("the cursor .mdc is still written — cursor reads AGENTS.md")
	}
}

func TestAStaleCursorRuleIsRemoved(t *testing.T) {
	dir := t.TempDir()
	mdc := filepath.Join(dir, ".cursor", "rules", "club.mdc")
	if err := os.MkdirAll(filepath.Dir(mdc), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mdc, []byte("stale protocol\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := contracts.Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mdc); err == nil {
		t.Fatal("a stale cursor rule survived a contract rewrite — agents keep reading it")
	}
	if _, err := os.Stat(filepath.Join(dir, ".cursor")); err == nil {
		t.Fatal(".cursor/ was left behind empty")
	}
}

func TestRemovingTheStaleRuleKeepsSomebodyElsesCursorRules(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, ".cursor", "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"club.mdc", "house-style.mdc"} {
		if err := os.WriteFile(filepath.Join(rules, name), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := contracts.Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(rules, "house-style.mdc")); err != nil {
		t.Fatalf("a teammate's own cursor rule was deleted: %v", err)
	}
}

func TestTheContractTellsAgentsToPullBeforeTheyWork(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	if !strings.Contains(body, "club pull") {
		t.Fatalf("nothing tells the agent to pull before it starts:\n%s", body)
	}
	pull := strings.Index(body, "club pull")
	sync := strings.Index(body, contracts.ProtocolMarker)
	if pull > sync {
		t.Fatalf("the contract puts sync before pull, which is not the order of the work:\n%s", body)
	}
}

func TestEveryContractDeclaresWhatItMustNotLose(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	if len(contracts.Files) == 0 {
		t.Fatal("no contract files declared")
	}
	for _, rel := range contracts.Files {
		needle := contracts.Requires(rel)
		if needle == "" {
			t.Fatalf("%s declares nothing it must not lose, so the merge guard cannot check it", rel)
		}
		if body := read(t, dir, rel); !strings.Contains(body, needle) {
			t.Fatalf("%s does not contain its own required marker %q:\n%s", rel, needle, body)
		}
	}
}

func TestContractSizesTheWorkToFitBetweenSyncs(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "size01"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	for _, needle := range []string{"10 minutes", "20 minutes", "more than one slice", "steel thread"} {
		if !strings.Contains(body, needle) {
			t.Fatalf("AGENTS.md does not bound the work to one sync interval (missing %q):\n%s", needle, body)
		}
	}
}

func TestContractRequiresTheAgentToHaveSeenItWorkBeforeSyncing(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "seen01"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	for _, needle := range []string{"have not seen run", "does not build or start"} {
		if !strings.Contains(body, needle) {
			t.Fatalf("AGENTS.md does not require the agent to verify before it publishes (missing %q):\n%s", needle, body)
		}
	}
}

func TestContractForbidsTheRepoWideChangesThatConflictEveryBranch(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "fmt01"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	for _, needle := range []string{"reformat", "linters"} {
		if !strings.Contains(body, needle) {
			t.Fatalf("AGENTS.md does not forbid the repo-wide change that conflicts every branch (missing %q):\n%s", needle, body)
		}
	}
}

func TestContractTellsAgentsToMatchTheStackAlreadyOnMain(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "stak01"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	for _, needle := range []string{"already on main", "sync it alone"} {
		if !strings.Contains(body, needle) {
			t.Fatalf("AGENTS.md does not tell agents to match the stack on main (missing %q):\n%s", needle, body)
		}
	}
}

func TestContractOverridesTheOperatorsUsualEngineeringConventions(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "ovr01"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	if !strings.Contains(body, "overrides your usual engineering conventions") {
		t.Fatalf("AGENTS.md does not override the operator's usual conventions for this tree:\n%s", body)
	}
	if !strings.Contains(body, "outside this work tree") {
		t.Fatalf("AGENTS.md does not say which conventions it overrides:\n%s", body)
	}
}

func TestContractForbidsAgentsFromAcknowledgingDemoModeThemselves(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "demo01"); err != nil {
		t.Fatal(err)
	}
	body := read(t, dir, "AGENTS.md")
	if !strings.Contains(body, "Never add `--during-demo` yourself") || !strings.Contains(body, "ask your human") {
		t.Fatalf("the contract does not forbid an agent from adding --during-demo on its own:\n%s", body)
	}
}

func TestContractStaysShortEnoughToBeRead(t *testing.T) {
	dir := t.TempDir()
	writeBrief(t, dir, "a mobile website for tracking plants")
	if err := contracts.Install(dir, "slim01"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(read(t, dir, "AGENTS.md"), "\n"); n > 120 {
		t.Fatalf("AGENTS.md is %d lines — over the 120-line budget; cut a rule before adding one", n)
	}
}

func writeBrief(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".club"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".club", "brief.md"), []byte(text+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return string(b)
}
