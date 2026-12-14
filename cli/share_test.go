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
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/share"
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

func TestShareWithEveryAnswerRunsStraightThroughAndSeedsFromTheBranchHistory(t *testing.T) {
	dir := shareRepo(t)
	out, calls := runShareCmd(t, "", "--agent", "--host=laptop")
	if len(calls) != 1 {
		t.Fatalf("expected one start, got %v\n%s", calls, out)
	}
	c := calls[0]
	root, _ := filepath.EvalSymlinks(dir)
	if !hasArg(c.args, "--seed-repo", root, "--seed-branch", "main") || hasArg(c.args, "--seed") {
		t.Fatalf("delegated args %v, want --seed-repo %s --seed-branch main", c.args, root)
	}
	if !hasArg(c.args, "--no-console") || !hasArg(c.args, "--interactive=false") || hasArg(c.args, "--box") ||
		!hasArg(c.args, "--control", "http://127.0.0.1:1") {
		t.Fatalf("delegated args %v", c.args)
	}
	if !strings.Contains(out, "sharing main · 2 files · left out: .env.local, with its history") {
		t.Fatalf("output:\n%s", out)
	}
	if !hasArg(c.args, "--source-folder", root, "--source-branch", "main") || hasArg(c.args, "--source-base") {
		t.Fatalf("the start records the folder for club sync: %v", c.args)
	}
	if !strings.Contains(out, "1 uncommitted change stays on this machine for now. Run `club sync` in this folder when ready, and teammates' merged work comes back into this folder.") {
		t.Fatalf("two-way hint:\n%s", out)
	}
}

func TestShareFallsBackToACopyWhenASecretWasEverCommittedAndSaysWhich(t *testing.T) {
	dir := shareRepo(t)
	id := sbGit.Identity{Name: "t", Email: "t@example.invalid"}
	g := func(args ...string) {
		if err := (&sbGit.Cmd{Dir: dir, Env: id.EnvVars()}).Run(context.Background(), args...); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("OOPS=1\n"), 0o644)
	g("add", "-f", ".env")
	g("commit", "-q", "-m", "oops")
	g("rm", "-q", "--cached", ".env")
	g("commit", "-q", "-m", "remove it")
	out, calls := runShareCmd(t, "", "--agent", "--host=laptop")
	if len(calls) != 1 || !hasArg(calls[0].args, "--seed") || hasArg(calls[0].args, "--seed-repo") {
		t.Fatalf("calls %v\n%s", calls, out)
	}
	if strings.Join(calls[0].files, ",") != ".gitignore,index.js" {
		t.Fatalf("seeded %v, want the committed files only", calls[0].files)
	}
	if !strings.Contains(out, "a copy of the files, not the history: .env was committed on this branch") {
		t.Fatalf("output:\n%s", out)
	}
	if !hasArg(calls[0].args, "--source-base") || !strings.Contains(out, "Sync is one-way here") || strings.Contains(out, "comes back") {
		t.Fatalf("a copy seed records a base and says sync is one-way: %v\n%s", calls[0].args, out)
	}
	_, calls = runShareCmd(t, "", "--agent", "--yes", "--host=box")
	if len(calls) != 1 || !hasArg(calls[0].args, "--seed") || !hasArg(calls[0].args, "--box") || hasArg(calls[0].args, "--then-box") {
		t.Fatalf("with a secret in the history, a box starts on the box from the copy: %v", calls)
	}
}

func TestSharePromptsAPersonOnceAndBStartsHereWithHistoryThenMovesToABox(t *testing.T) {
	shareRepo(t)
	out, calls := runShareCmd(t, "b\n", "--agent=false")
	if !strings.Contains(out, "Start a Clubhouse session from this folder?") || len(calls) != 1 {
		t.Fatalf("calls %v\n%s", calls, out)
	}
	if !hasArg(calls[0].args, "--seed-repo") || !hasArg(calls[0].args, "--then-box") || hasArg(calls[0].args, "--box") || hasArg(calls[0].args, "--seed") {
		t.Fatalf("a box starts here with the history, then moves: %v", calls[0].args)
	}
	if !strings.Contains(out, share.ThenBoxLine) || !strings.Contains(out, "teammates' merged work comes back into this folder") {
		t.Fatalf("it says so, and sync stays two-way:\n%s", out)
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

func TestSyncInASharedFolderWhoseSessionIsGoneSaysSo(t *testing.T) {
	dir := shareRepo(t)
	if err := share.SaveSource(filepath.Join(session.Home(), "sessions", "gone12"), share.Source{Dir: dir, Branch: "main", TwoWay: true}); err != nil {
		t.Fatal(err)
	}
	code, out, errb := run("sync")
	if code == 0 || !strings.Contains(out+errb, "shared to session gone12, which isn't on this machine any more") {
		t.Fatalf("exit %d:\n%s%s", code, out, errb)
	}
}

func TestSyncInASharedFolderRefusesToTakeBackEditsYouDiscardedUnlessToldTo(t *testing.T) {
	dir := shareRepo(t)
	if err := (session.Session{PIN: "und123"}).Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte("synced edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := share.TakeSnapshot(context.Background(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := share.SaveSource(session.ForPin("und123").Root, share.Source{Dir: dir, Branch: "main", TwoWay: true, Snapshot: snap.Commit}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errb := run("sync")
	if code == 0 || !strings.Contains(out+errb, "would remove your earlier synced changes to index.js") || !strings.Contains(out+errb, "club sync --yes") {
		t.Fatalf("exit %d:\n%s%s", code, out, errb)
	}

	_, out, errb = run("sync", "--yes")
	if !strings.Contains(out+errb, "this removes your earlier synced changes to index.js from the session, as --yes asked") {
		t.Fatalf("with --yes it says so and goes on:\n%s%s", out, errb)
	}
}
