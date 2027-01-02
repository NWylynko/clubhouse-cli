package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/firstrun"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/share"
)

func shareForm(t *testing.T, stdin string, plan firstrun.Plan) (string, []string, error) {
	t.Helper()
	var got []string
	shareDelegate = func(a []string) error { got = a; return nil }
	t.Cleanup(func() { shareDelegate = nil })
	cmd := NewRootCmd()
	var out bytes.Buffer
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&out)
	err := shareFromForm(cmd, plan)
	return out.String(), got, err
}

func TestSharingFromTheFormCarriesItsAnswersAndDoesNotAskAgain(t *testing.T) {
	dir := shareRepo(t)
	if err := sbGit.Run(context.Background(), dir, "branch", "feat"); err != nil {
		t.Fatal(err)
	}
	opus, mini := firstrun.Agent{Harness: "claude", Model: "opus"}, firstrun.Agent{Harness: "codex"}
	out, args, err := shareForm(t, "", firstrun.Plan{
		ShareRepo: true, ShareBranch: "feat", Box: true, Merger: opus, Watcher: opus, Setup: mini,
		Repo: firstrun.RepoOffer{Root: dir},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range [][]string{{"--seed-branch", "feat"}, {"--then-box"}, {"--agent-merger", "claude:opus"},
		{"--agent-watcher", "claude:opus"}, {"--agent-setup", "codex"}, {"--interactive=false"}} {
		if !hasArg(args, want...) {
			t.Errorf("args lack %v: %v", want, args)
		}
	}
	if strings.Contains(out, "[Y/n]") || !strings.Contains(out, "left out: .env.local") {
		t.Errorf("sharing should say what is left out and ask nothing:\n%s", out)
	}
}

func TestSharingFromTheFormStillKeepsAHistoryWithSecretsAtHome(t *testing.T) {
	dir := shareRepo(t)
	id := sbGit.Identity{Name: "t", Email: "t@example.invalid"}
	for _, args := range [][]string{{"add", "-f", ".env.local"}, {"commit", "-q", "-m", "oops"}} {
		if err := (&sbGit.Cmd{Dir: dir, Env: id.EnvVars()}).Run(context.Background(), args...); err != nil {
			t.Fatal(err)
		}
	}
	out, args, err := shareForm(t, "", firstrun.Plan{ShareRepo: true, Repo: firstrun.RepoOffer{Root: dir}})
	if err != nil {
		t.Fatal(err)
	}
	if hasArg(args, "--seed-repo") || !hasArg(args, "--seed") || !strings.Contains(out, "not the history") {
		t.Errorf("a committed secret must mean a copy of the files, not the history: %v\n%s", args, out)
	}
}

func TestSharingFromTheFormRefusesTheHomeFolderAndCommitsNothingWithoutAYes(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	dir := t.TempDir()
	if err := sbGit.Run(context.Background(), dir, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := firstrun.Plan{ShareRepo: true, Repo: firstrun.RepoOffer{Root: dir}}
	for _, answer := range []string{"n\n", ""} {
		out, args, err := shareForm(t, answer, plan)
		if err != nil || args != nil || !strings.Contains(out, "nothing was started") {
			t.Errorf("answer %q: args %v, err %v\n%s", answer, args, err, out)
		}
	}
	t.Setenv("HOME", dir)
	if _, args, err := shareForm(t, "y\n", plan); args != nil || !errors.Is(err, share.ErrNotAProjectFolder) {
		t.Errorf("the home folder was not refused: args %v, err %v", args, err)
	}
	if sbGit.Run(context.Background(), dir, "rev-parse", "-q", "--verify", "HEAD") == nil {
		t.Error("something was committed")
	}
}

func TestAnEmptyAppCanStillStartFromTheHomeFolderWithoutWalkingIt(t *testing.T) {
	shareRepo(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(home)
	if err := os.WriteFile(filepath.Join(home, "notes.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, calls := runShareCmd(t, "\n", "--from=new", "--agent=false")
	if len(calls) != 1 || hasArg(calls[0].args, "--seed") || hasArg(calls[0].args, "--seed-repo") {
		t.Fatalf("want one new blank app, got %v\n%s", calls, out)
	}
	if !strings.Contains(out, "Start a new blank app? [Y/n]") {
		t.Errorf("the prompt:\n%s", out)
	}
	if hasArg(calls[0].args, "--box=false") {
		t.Errorf("nobody asked for laptops: %v", calls[0].args)
	}
	out, calls = runShareCmd(t, "\n", "--from=new", "--agent=false", "--host=laptop")
	if len(calls) != 1 || !hasArg(calls[0].args, "--box=false") {
		t.Errorf("--host=laptop must keep a new app on laptops, got %v\n%s", calls, out)
	}
}
