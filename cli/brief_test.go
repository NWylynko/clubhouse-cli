package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/contracts"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

type briefSession struct {
	pin, origin, work, control string
}

func joinedForBrief(t *testing.T) briefSession {
	t.Helper()
	return joinedForBriefWith(t, map[string]string{"index.html": "hi\n"})
}

func joinedForBriefWith(t *testing.T, files map[string]string) briefSession {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	ctx := context.Background()
	const pin = "brf123"
	p := session.ForPin(pin)
	origin := filepath.Join(t.TempDir(), "origin.git")
	seed := t.TempDir()
	id := sbGit.SessionIdentity("club", pin)
	c := &sbGit.Cmd{Dir: seed, Env: id.EnvVars()}
	for _, args := range [][]string{{"init", "-b", "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := contracts.Install(seed, pin); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(seed, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(seed, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "seed"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := sbGit.Run(ctx, "", "clone", "--bare", seed, origin); err != nil {
		t.Fatal(err)
	}
	if err := syncengine.CloneClient(ctx, origin, p.Work, "client/alice", sbGit.SessionIdentity("alice", pin)); err != nil {
		t.Fatal(err)
	}
	if err := sbGit.Run(ctx, "", "clone", "--bare", origin, p.Main); err != nil {
		t.Fatal(err)
	}
	if err := (session.Session{PIN: pin, Role: session.RoleClient, Branch: "client/alice"}).Save(); err != nil {
		t.Fatal(err)
	}
	control := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(control.Close)
	return briefSession{pin: pin, origin: origin, work: p.Work, control: control.URL}
}

func onBranch(t *testing.T, origin, branch, rel string) string {
	t.Helper()
	out, err := sbGit.Output(context.Background(), origin, "show", branch+":"+rel)
	if err != nil {
		return ""
	}
	return out
}

func TestClubBriefPublishesTheBriefAndTheContractSectionFromAnyMember(t *testing.T) {
	s := joinedForBrief(t)

	code, out, errb := run("brief", "a tiny todo web app", "--pin", s.pin, "--control", s.control)
	if code != 0 {
		t.Fatalf("club brief exited %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	if got := strings.TrimSpace(onBranch(t, s.origin, "client/alice", contracts.BriefFile)); got != "a tiny todo web app" {
		t.Fatalf("%s on the member's published branch = %q, want the new brief", contracts.BriefFile, got)
	}
	if agents := onBranch(t, s.origin, "client/alice", "AGENTS.md"); !strings.Contains(agents, "## What we're building\n\na tiny todo web app\n") {
		t.Fatalf("the published AGENTS.md has no brief section for the new brief:\n%s", agents)
	}

	code, out, _ = run("brief", "--pin", s.pin, "--control", s.control)
	if code != 0 || strings.TrimSpace(out) != "a tiny todo web app" {
		t.Fatalf("club brief with no argument = %d %q, want the current brief", code, out)
	}

	code, out, errb = run("brief", "a", "todo", "app", "with", "auth", "--pin", s.pin, "--control", s.control)
	if code != 0 {
		t.Fatalf("changing the brief exited %d\n%s%s", code, out, errb)
	}
	if got := strings.TrimSpace(onBranch(t, s.origin, "client/alice", contracts.BriefFile)); got != "a todo app with auth" {
		t.Fatalf("changed brief on the branch = %q, want the words joined", got)
	}
}

func TestClubBriefRefusesToPublishUnsyncedWorkAlongWithTheBrief(t *testing.T) {
	s := joinedForBrief(t)
	if err := os.WriteFile(filepath.Join(s.work, "half-done.js"), []byte("todo(\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errb := run("brief", "a tiny todo web app", "--pin", s.pin, "--control", s.control)
	if code == 0 {
		t.Fatalf("club brief published with unsynced work in the tree:\n%s", out)
	}
	if !strings.Contains(errb, "half-done.js") || !strings.Contains(errb, "club sync") {
		t.Fatalf("club brief refusal should name the unsynced file and say to sync it first:\n%s", errb)
	}
	if got := onBranch(t, s.origin, "client/alice", contracts.BriefFile); got != "" {
		t.Fatalf("a refused club brief still published %q", got)
	}
	if got := onBranch(t, s.origin, "client/alice", "half-done.js"); got != "" {
		t.Fatal("a refused club brief published the unsynced file")
	}
}

func TestTheContractSaysWhichClubFilesAgentsMayEditAndThatAgentsMdIsGenerated(t *testing.T) {
	dir := t.TempDir()
	if err := contracts.Install(dir, "brf123"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	agents := string(b)
	for _, want := range []string{"`.club/runtime.env`", "`.club/run.json`", "`club brief", "never edit `AGENTS.md`"} {
		if !strings.Contains(agents, want) {
			t.Errorf("the contract does not say %q", want)
		}
	}
	if strings.Contains(agents, "Everything else under `.club/` belongs to club. Do not edit it.") {
		t.Error("the contract still has the blanket .club/ rule an agent broke to set a brief")
	}
}

func TestClubBriefOnASessionThatAlreadyHasAProjectDoesNotStartAnAdaptPass(t *testing.T) {
	s := joinedForBriefWith(t, map[string]string{
		"project.godot": "config_version=5\n",
		"main.tscn":     "[gd_scene format=3]\n",
	})

	code, out, errb := run("brief", "a small 2D platformer in Godot", "--pin", s.pin, "--control", s.control)
	if code != 0 {
		t.Fatalf("club brief exited %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	if got := strings.TrimSpace(onBranch(t, s.origin, "client/alice", contracts.BriefFile)); got != "a small 2D platformer in Godot" {
		t.Fatalf("%s on the member's branch = %q, want the new brief", contracts.BriefFile, got)
	}
	if onBranch(t, s.origin, "client/alice", conductor.MarkerFile) == "" {
		t.Fatalf("the brief landed on a session that already has a project without %s, so the setup role would start an adapt pass on it", conductor.MarkerFile)
	}
}

func TestClubBriefOnAnEmptySessionStillLeavesTheProjectToTheSetupRole(t *testing.T) {
	s := joinedForBriefWith(t, nil)

	code, out, errb := run("brief", "a tiny todo web app", "--pin", s.pin, "--control", s.control)
	if code != 0 {
		t.Fatalf("club brief exited %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	if got := onBranch(t, s.origin, "client/alice", conductor.MarkerFile); got != "" {
		t.Fatalf("club brief on an empty session wrote %s (%q), so nothing would ever scaffold the project", conductor.MarkerFile, got)
	}
}
