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

func TestMirrorAnswerReportsWhetherACredentialExists(t *testing.T) {
	onlyHarness(t, "claude")
	base := firstrun.Detect("")
	p, out := ask(t, "\n\ngit@github.com:nick/hack.git\n", base)
	if p.MirrorURL != "git@github.com:nick/hack.git" {
		t.Fatalf("mirror url = %q — the URL must still be accepted", p.MirrorURL)
	}
	if !strings.Contains(strings.ToLower(out), "no github token") {
		t.Fatalf("did not warn that mirroring cannot push yet:\n%s", out)
	}

	t.Setenv("GH_TOKEN", "ghp_xxx")
	_, out = ask(t, "\n\ngit@github.com:nick/hack.git\n", base)
	if !strings.Contains(out, "GH_TOKEN") || strings.Contains(strings.ToLower(out), "no github token") {
		t.Fatalf("did not report the credential it found:\n%s", out)
	}
}

func TestTheSeedReposOriginIsNeverTakenAsTheMirror(t *testing.T) {
	onlyHarness(t, "claude")
	gittest.RequireBin(t)
	seed := t.TempDir()
	mustGit(t, seed, "init")
	mustGit(t, seed, "remote", "add", "origin", "https://git.example.invalid/org/repo.git")

	base := firstrun.Detect(seed)
	if !base.Seeded || base.MirrorURL != "" {
		t.Fatalf("want a seeded plan with no mirror, got %+v", base)
	}
	if p, _ := ask(t, strings.Repeat("\n", 12), base); p.MirrorURL != "" {
		t.Fatalf("Enter turned the seed's origin into the mirror: %q", p.MirrorURL)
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
	if p.BoxTarget != "" {
		t.Fatalf("a remembered machine must not be used unasked: %+v", p)
	}
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if err := sbGit.Run(t.Context(), dir, args...); err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
}
