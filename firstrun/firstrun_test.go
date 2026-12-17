package firstrun_test

import (
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/firstrun"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func onlyHarness(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
}

func ask(t *testing.T, keystrokes string, base firstrun.Plan, asked ...string) (firstrun.Plan, string) {
	t.Helper()
	set := map[string]bool{}
	for _, a := range asked {
		set[a] = true
	}
	var out strings.Builder
	p, err := firstrun.Ask(strings.NewReader(keystrokes), &out, base, set, firstrun.Remembered{})
	if err != nil {
		t.Fatalf("Ask: %v\n%s", err, out.String())
	}
	return p, out.String()
}

func TestEnterThroughTakesEveryDetectedDefault(t *testing.T) {
	onlyHarness(t, "claude")
	base := firstrun.Detect("")
	p, out := ask(t, strings.Repeat("\n", 12), base)

	for role, a := range map[string]firstrun.Agent{"merger": p.Merger, "error-watcher": p.Watcher, "setup": p.Setup} {
		if a.Harness != "claude" {
			t.Fatalf("%s harness = %q, want the one detected CLI", role, a.Harness)
		}
		if a.Model != "" {
			t.Fatalf("%s model = %q, want blank (the CLI's own default)", role, a.Model)
		}
	}
	if p.Brief != "" || p.BoxTarget != "" || len(p.Install) != 0 || len(p.Dev) != 0 || p.MirrorURL != "" {
		t.Fatalf("Enter-through invented an answer: %+v", p)
	}
	if !strings.Contains(out, "claude") {
		t.Fatalf("transcript never showed what was detected:\n%s", out)
	}
}

func TestPerRoleAgentsAndModels(t *testing.T) {
	onlyHarness(t, "claude", "codex")
	base := firstrun.Detect("")
	p, _ := ask(t, "n\n1\nopus\n2\n\n1\n\n\n\n\n\n\n", base)

	if p.Merger != (firstrun.Agent{Harness: "claude", Model: "opus"}) {
		t.Fatalf("merger = %+v", p.Merger)
	}
	if p.Watcher != (firstrun.Agent{Harness: "codex"}) {
		t.Fatalf("watcher = %+v", p.Watcher)
	}
	if p.Setup != (firstrun.Agent{Harness: "claude"}) {
		t.Fatalf("setup = %+v", p.Setup)
	}
}

func TestFlagsArePreAnsweredAndNeverAsked(t *testing.T) {
	onlyHarness(t, "claude", "codex")
	base := firstrun.Detect("")
	base.Merger = firstrun.Agent{Harness: "codex"}
	base.Watcher = firstrun.Agent{Harness: "codex"}
	base.Setup = firstrun.Agent{Harness: "codex"}
	base.Brief = "x"
	base.Dev = []string{"make", "dev"}

	p, out := ask(t, "\n\n\n", base, "agents", "brief", "dev")

	for _, q := range []string{"what are we building", "dev command", "whole fleet"} {
		if strings.Contains(strings.ToLower(out), q) {
			t.Fatalf("asked a question already answered by a flag (%q):\n%s", q, out)
		}
	}
	if p.Brief != "x" || strings.Join(p.Dev, " ") != "make dev" || p.Merger.Harness != "codex" {
		t.Fatalf("flag answers did not survive: %+v", p)
	}
}

func TestBoxAnswerIsJustYes(t *testing.T) {
	onlyHarness(t, "claude")
	base := firstrun.Detect("")
	p, out := ask(t, "\n\n\ny\n\n\n", base)
	if !p.Box {
		t.Fatalf("a yes to the box question did not ask for a box: %+v", p)
	}
	if p.BoxTarget != "" {
		t.Fatalf("the managed answer invented an ssh target: %q", p.BoxTarget)
	}
	if strings.Contains(strings.ToLower(out), "ssh target") {
		t.Fatalf("the managed box question still asks for a machine:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "not your backup") {
		t.Fatalf("the box question does not say we are not the backup:\n%s", out)
	}
}

func TestMirrorAnswerReportsWhetherACredentialExists(t *testing.T) {
	onlyHarness(t, "claude")
	base := firstrun.Detect("")
	p, out := ask(t, "\n\n\n\n\ngit@github.com:nick/hack.git\n", base)
	if p.MirrorURL != "git@github.com:nick/hack.git" {
		t.Fatalf("mirror url = %q — the URL must still be accepted", p.MirrorURL)
	}
	if !strings.Contains(strings.ToLower(out), "no github token") {
		t.Fatalf("did not warn that mirroring cannot push yet:\n%s", out)
	}

	t.Setenv("GH_TOKEN", "ghp_xxx")
	_, out = ask(t, "\n\n\n\n\ngit@github.com:nick/hack.git\n", base)
	if !strings.Contains(out, "GH_TOKEN") || strings.Contains(strings.ToLower(out), "no github token") {
		t.Fatalf("did not report the credential it found:\n%s", out)
	}
}

func TestMirrorQuestionSaysDeferringIsFree(t *testing.T) {
	onlyHarness(t, "claude")
	base := firstrun.Detect("")
	_, out := ask(t, strings.Repeat("\n", 12), base)
	if !strings.Contains(out, "club export") {
		t.Fatalf("the github question never mentions the no-account way to keep your work:\n%s", out)
	}
}

func TestMirrorDefaultsToTheSeedRepoOrigin(t *testing.T) {
	onlyHarness(t, "claude")
	gittest.RequireBin(t)
	seed := t.TempDir()
	mustGit(t, seed, "init")
	mustGit(t, seed, "remote", "add", "origin", "git@github.com:nick/brought.git")

	base := firstrun.Detect(seed)
	if base.MirrorURL != "git@github.com:nick/brought.git" {
		t.Fatalf("seed origin not used as the mirror pre-fill: %q", base.MirrorURL)
	}
	p, _ := ask(t, strings.Repeat("\n", 12), base)
	if p.MirrorURL != "git@github.com:nick/brought.git" {
		t.Fatalf("Enter did not accept the pre-filled mirror: %q", p.MirrorURL)
	}
}

func TestUnavailableHarnessIsRejectedNotDowngraded(t *testing.T) {
	onlyHarness(t, "claude")
	base := firstrun.Detect("")
	p, out := ask(t, "y\ncodex\nclaude\n\n\n\n\n\n\n", base)
	if p.Merger.Harness != "claude" {
		t.Fatalf("merger = %+v", p.Merger)
	}
	if !strings.Contains(strings.ToLower(out), "not installed") {
		t.Fatalf("rejection did not say why:\n%s", out)
	}
}

func TestMachineDefaultsPrefillANewSession(t *testing.T) {
	onlyHarness(t, "claude", "codex")
	home := t.TempDir()
	t.Setenv("CLUB_HOME", home)

	if err := firstrun.SaveDefaults(firstrun.Plan{
		Merger:    firstrun.Agent{Harness: "codex", Model: "gpt-5-codex"},
		Watcher:   firstrun.Agent{Harness: "codex", Model: "gpt-5-codex"},
		Setup:     firstrun.Agent{Harness: "codex", Model: "gpt-5-codex"},
		BoxTarget: "nick@remote-box",
		Brief:     "last session's brief",
		Dev:       []string{"make", "dev"},
	}); err != nil {
		t.Fatal(err)
	}

	d := firstrun.Defaults()
	if d.Merger.Harness != "codex" || d.Merger.Model != "gpt-5-codex" {
		t.Fatalf("harness not remembered: %+v", d)
	}
	if d.BoxTarget != "nick@remote-box" {
		t.Fatalf("box target not remembered: %q", d.BoxTarget)
	}
	if len(d.Dev) != 0 {
		t.Fatalf("detected run commands must never be remembered on the machine: %+v", d)
	}

	base := firstrun.Detect("")
	base = firstrun.ApplyDefaults(base, d)
	if base.Merger.Harness != "codex" {
		t.Fatalf("defaults did not pre-fill a new session: %+v", base)
	}
	p, _ := ask(t, strings.Repeat("\n", 12), base)
	if p.Merger.Harness != "codex" || p.Merger.Model != "gpt-5-codex" {
		t.Fatalf("Enter did not accept the remembered pre-fill: %+v", p.Merger)
	}
	if p.Box || p.BoxTarget != "" {
		t.Fatalf("a remembered box must not provision one unasked: %+v", p)
	}
}

func TestSeedChangesTheBriefQuestionToAdaptWording(t *testing.T) {
	onlyHarness(t, "claude")
	base := firstrun.Detect("")
	base.Seeded = true
	_, out := ask(t, strings.Repeat("\n", 12), base)
	if !strings.Contains(strings.ToLower(out), "turn this repo into") {
		t.Fatalf("seeded run did not name adapt mode:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "leave it as-is") {
		t.Fatalf("seeded run did not offer leaving the repo alone:\n%s", out)
	}
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if err := sbGit.Run(t.Context(), dir, args...); err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
}
