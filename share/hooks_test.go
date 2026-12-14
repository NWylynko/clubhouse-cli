package share

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var commitHooks = []string{"pre-commit", "prepare-commit-msg", "commit-msg", "pre-merge-commit", "post-commit", "post-merge"}

func failingHusky(t *testing.T, dir string) string {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "hooks-ran")
	if err := os.MkdirAll(filepath.Join(dir, ".husky"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, h := range commitHooks {
		body := "#!/bin/sh\necho " + h + " >> '" + trace + "'\necho 'commitlint: subject may not be empty [subject-empty]' >&2\nexit 1\n"
		if err := os.WriteFile(filepath.Join(dir, ".husky", h), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, dir, "config", "core.hooksPath", ".husky")
	return trace
}

func hooksThatRan(trace string) string {
	b, _ := os.ReadFile(trace)
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\n", ", "))
}

func TestSyncingBothWaysNeverRunsTheProjectsHooksOnClubsOwnCommits(t *testing.T) {
	s := newTwoWaySession(t)
	inFolder := failingHusky(t, s.src)
	inSession := failingHusky(t, s.work)
	writeFiles(t, s.src, map[string]string{"a.js": "a mine\n"})
	gitIn(t, s.src, "-c", "core.hooksPath=/dev/null", "commit", "-qam", "mine")
	mustSync(t, s)
	mergerLands(t, s.work)
	teammateLands(t, s.bare, "t.js", "teammate\n")
	writeFiles(t, s.src, map[string]string{"b.js": "b mine, uncommitted\n"})

	d := mustSync(t, s)

	if d.Merged == "" {
		t.Fatalf("teammates' work should have come in: %+v", d)
	}
	if ran := hooksThatRan(inFolder); ran != "" {
		t.Fatalf("club's own commits in your folder ran your project's hooks: %s", ran)
	}
	if ran := hooksThatRan(inSession); ran != "" {
		t.Fatalf("club's own commits in the session's work tree ran the project's hooks: %s", ran)
	}
}

func TestCommitFirstRunsYourHooksAndSaysWhichOneStoppedIt(t *testing.T) {
	isolatedHome(t)
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	trace := failingHusky(t, dir)
	writeFiles(t, dir, map[string]string{"a.js": "a\n"})
	r, err := Inspect(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = CommitFirst(context.Background(), r)

	if ran := hooksThatRan(trace); !strings.HasPrefix(ran, "pre-commit") {
		t.Fatalf("a commit you asked for should run your hooks; ran: %q", ran)
	}
	if err == nil {
		t.Fatal("the failing pre-commit hook should have stopped the commit")
	}
	for _, want := range []string{"pre-commit hook", ".husky/pre-commit", "subject-empty", "git commit --no-verify"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the error should name the hook, show what it said and how to skip it (missing %q):\n%v", want, err)
		}
	}
}
