package conductor_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

var leftPathInPrompt = regexp.MustCompile(`one short line per item to (\S+)`)

func mainFile(t *testing.T, s *conductor.Setup, rel string) string {
	t.Helper()
	out, err := sbGit.Output(context.Background(), s.Host.Bare, "show", "main:"+rel)
	if err != nil {
		t.Fatalf("main:%s: %v", rel, err)
	}
	return out
}

func TestSetupIsToldToFinishWhatItBuildsAndToFixPlaceholdersItLeft(t *testing.T) {
	captureLog(t)
	var prompts []string
	s := &conductor.Setup{
		Host: briefedHost(t), ID: sbGit.SessionIdentity("conductor", "bkoff1"), Harness: "claude",
		Agent: func(_ context.Context, dir, prompt string, _ func(string)) error {
			prompts = append(prompts, prompt)
			body := "export const list = []\n// TODO: add the list view\nexport function save() { throw new Error('not implemented') }\n"
			if len(prompts) > 1 {
				body = "export const list = []\nexport function save(x) { list.push(x) }\n"
			}
			return os.WriteFile(filepath.Join(dir, "app.js"), []byte(body), 0o644)
		},
	}
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(prompts) != 2 {
		t.Fatalf("expected the build and one finishing pass, got %d prompts", len(prompts))
	}
	if !strings.Contains(prompts[0], "No TODO or FIXME") {
		t.Fatalf("the setup rules say to finish what it builds:\n%s", prompts[0])
	}
	for _, want := range []string{"app.js:2", "TODO: add the list view", "app.js:3", "not implemented"} {
		if !strings.Contains(prompts[1], want) {
			t.Errorf("the finishing prompt lacks %q:\n%s", want, prompts[1])
		}
	}
	if got := mainFile(t, s, "app.js"); strings.Contains(got, "TODO") || strings.Contains(got, "not implemented") {
		t.Fatalf("main still has the placeholders:\n%s", got)
	}
	if len(s.Unfinished) != 0 {
		t.Fatalf("unfinished %v", s.Unfinished)
	}
}

func TestSetupDoesNotCountPlaceholdersThatWereAlreadyThere(t *testing.T) {
	captureLog(t)
	h := briefedHost(t)
	ctx := context.Background()
	work := t.TempDir()
	id := sbGit.SessionIdentity("test", "bkoff1")
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	for _, args := range [][]string{{"clone", "-q", h.Bare, "."}, {"checkout", "-q", "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(work, "old.js"), []byte("// TODO: theirs, on purpose\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "existing project"}, {"push", "-q", "origin", "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	runs := 0
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "bkoff1"), Harness: "claude",
		Agent: func(_ context.Context, dir, _ string, _ func(string)) error {
			runs++
			return os.WriteFile(filepath.Join(dir, "new.js"), []byte("export const x = 1\n"), 0o644)
		},
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatalf("a TODO the project already had is not setup's to fix: %d runs", runs)
	}
}

func TestWhatSetupLeftForTheTeamComesBack(t *testing.T) {
	captureLog(t)
	s := &conductor.Setup{
		Host: briefedHost(t), ID: sbGit.SessionIdentity("conductor", "bkoff1"), Harness: "claude",
		Agent: func(_ context.Context, dir, prompt string, _ func(string)) error {
			m := leftPathInPrompt.FindStringSubmatch(prompt)
			if m == nil {
				t.Fatalf("the prompt names no file for what has to wait:\n%s", prompt)
			}
			if rel, err := filepath.Rel(dir, m[1]); err != nil || !strings.HasPrefix(rel, "..") {
				t.Fatalf("the file for what has to wait is inside the repo: %s", m[1])
			}
			if err := os.WriteFile(m[1], []byte("dark mode\n\n sharing lists by link \n"), 0o644); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "app.js"), []byte("export const x = 1\n"), 0o644)
		},
	}
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"dark mode", "sharing lists by link"}; !reflect.DeepEqual(s.LeftForTeam, want) {
		t.Fatalf("left for the team %v, want %v", s.LeftForTeam, want)
	}
	if got := conductor.LeftForTeamLine(s.LeftForTeam); got != "left for the team: dark mode; sharing lists by link" {
		t.Fatalf("line %q", got)
	}
}
