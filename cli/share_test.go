package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

type delegated struct {
	args  []string
	files []string
}

func shareRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	t.Setenv(shareInvokedEnv, "")
	dir := t.TempDir()
	id := sbGit.Identity{Name: "t", Email: "t@example.invalid"}
	g := func(args ...string) {
		if err := (&sbGit.Cmd{Dir: dir, Env: id.EnvVars()}).Run(context.Background(), args...); err != nil {
			t.Fatal(err)
		}
	}
	g("init", "-q", "-b", "main")
	for rel, body := range map[string]string{"index.js": "x\n", ".gitignore": "node_modules/\n"} {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g("add", "-A")
	g("commit", "-q", "-m", "init")
	_ = os.WriteFile(filepath.Join(dir, ".env.local"), []byte("S=1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "index.js"), []byte("edited\n"), 0o644)
	t.Chdir(dir)
	return dir
}

func runShareCmd(t *testing.T, stdin string, args ...string) (string, []delegated) {
	t.Helper()
	var calls []delegated
	shareDelegate = func(a []string) error {
		d := delegated{args: a}
		for i, x := range a {
			if x == "--seed" {
				_ = filepath.Walk(a[i+1], func(p string, info os.FileInfo, err error) error {
					if err == nil && !info.IsDir() {
						rel, _ := filepath.Rel(a[i+1], p)
						d.files = append(d.files, filepath.ToSlash(rel))
					}
					return nil
				})
				sort.Strings(d.files)
			}
		}
		calls = append(calls, d)
		return nil
	}
	t.Cleanup(func() { shareDelegate = nil })
	root := NewRootCmd()
	var out bytes.Buffer
	root.SetArgs(append([]string{"share", "--control", "http://127.0.0.1:1"}, args...))
	root.SetIn(strings.NewReader(stdin))
	root.SetOut(&out)
	root.SetErr(&out)
	if err := root.Execute(); err != nil {
		t.Fatalf("club share %v: %v\n%s", args, err, out.String())
	}
	return out.String(), calls
}

func hasArg(args []string, want ...string) bool {
	joined := " " + strings.Join(args, " ") + " "
	return strings.Contains(joined, " "+strings.Join(want, " ")+" ")
}

func TestShareInAgentModeWithoutFlagsPrintsTheQuestionsAndStartsNothing(t *testing.T) {
	shareRepo(t)
	t.Setenv(shareInvokedEnv, "npx clubhouse.sh")
	out, calls := runShareCmd(t, "", "--agent")
	if len(calls) != 0 {
		t.Fatalf("agent mode without flags must not start a session: %v", calls)
	}
	for _, want := range []string{"nohup npx clubhouse.sh --host=laptop --yes > club.log 2>&1 &", "Not shared: .env.local", "1 uncommitted change"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestShareWithEveryAnswerRunsStraightThroughAndSeedsOnlyTheCommittedTree(t *testing.T) {
	shareRepo(t)
	out, calls := runShareCmd(t, "", "--agent", "--host=laptop")
	if len(calls) != 1 {
		t.Fatalf("expected one start, got %v\n%s", calls, out)
	}
	c := calls[0]
	if !hasArg(c.args, "--no-console") || !hasArg(c.args, "--interactive=false") || hasArg(c.args, "--box") ||
		!hasArg(c.args, "--control", "http://127.0.0.1:1") {
		t.Fatalf("delegated args %v", c.args)
	}
	if strings.Join(c.files, ",") != ".gitignore,index.js" {
		t.Fatalf("seeded %v, want the committed files only", c.files)
	}
	if !strings.Contains(out, "sharing main · 2 files · left out: .env.local") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestSharePromptsAPersonOnceAndBForBoxHostsOnABox(t *testing.T) {
	shareRepo(t)
	out, calls := runShareCmd(t, "b\n", "--agent=false")
	if !strings.Contains(out, "Start a Clubhouse session from this folder?") || len(calls) != 1 || !hasArg(calls[0].args, "--box") {
		t.Fatalf("calls %v\n%s", calls, out)
	}
	if hasArg(calls[0].args, "--no-console") {
		t.Fatal("a person gets the live console")
	}
	out, calls = runShareCmd(t, "n\n", "--agent=false")
	if len(calls) != 0 || !strings.Contains(out, "nothing was started") {
		t.Fatalf("n cancels: %v\n%s", calls, out)
	}
}

func TestShareRejectsAnUnknownBranch(t *testing.T) {
	shareRepo(t)
	root := NewRootCmd()
	root.SetArgs([]string{"share", "--control", "http://127.0.0.1:1", "--yes", "--branch", "nope"})
	root.SetOut(&bytes.Buffer{})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "no such local branch") {
		t.Fatalf("err = %v", err)
	}
}
