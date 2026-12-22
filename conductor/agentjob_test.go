package conductor_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
)

func conflictIn(t *testing.T, f *conflictFixture, files ...string) {
	t.Helper()
	for _, rel := range files {
		writeCommitPush(t, f.ctx, f.ac, f.alice, rel, "alice "+rel+"\n", "alice "+rel, "client/alice")
		writeCommitPush(t, f.ctx, f.sc, f.seed, rel, "main "+rel+"\n", "main "+rel, "main")
	}
}

type editingAgent struct {
	calls   int
	prompts []string
	edit    func(dir string) error
}

func (a *editingAgent) run(_ context.Context, dir, prompt string, onActivity func(string)) error {
	a.calls++
	a.prompts = append(a.prompts, prompt)
	if onActivity != nil {
		onActivity("editing files")
	}
	return a.edit(dir)
}

func resolveMarkers(dir string, files ...string) error {
	for _, rel := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte("both sides of "+rel+"\n"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func TestTheAgentResolvesAConflictAcrossThreeFilesInOneMergeCommit(t *testing.T) {
	pin := "agt001"
	f := newConflictFixture(t, pin)
	conflictIn(t, f, "b.txt", "c.txt")
	states := &conductor.StateBoard{}
	var during controlplane.RoleAgent
	agent := &editingAgent{}
	agent.edit = func(dir string) error {
		during = states.Snapshot()[conductor.RoleMerger]
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, conductor.SummaryFile), []byte("kept both sides in all three files\n"), 0o644); err != nil {
			return err
		}
		return resolveMarkers(dir, "app.txt", "b.txt", "c.txt")
	}
	textCalls := 0
	m := jobMerger(f, pin, func(context.Context, string, string, string, []string) (map[string]string, error) {
		textCalls++
		return nil, nil
	})
	m.Agent, m.States = agent.run, states
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if agent.calls != 1 || textCalls != 0 {
		t.Fatalf("agent calls %d, text calls %d", agent.calls, textCalls)
	}
	for _, rel := range []string{"app.txt", "b.txt", "c.txt"} {
		if !strings.Contains(agent.prompts[0], rel) {
			t.Errorf("the prompt does not name %s", rel)
		}
		if got, _ := readMainFile(t, f, rel); got != "both sides of "+rel+"\n" {
			t.Errorf("main %s = %q", rel, got)
		}
	}
	if !strings.Contains(agent.prompts[0], "alice b.txt") || !strings.Contains(agent.prompts[0], "main c.txt") {
		t.Errorf("the prompt lacks the history of both sides:\n%s", agent.prompts[0])
	}
	parents, _ := sbGit.Output(f.ctx, f.box.Bare, "rev-list", "--parents", "-n1", "main")
	if n := len(strings.Fields(parents)); n != 3 {
		t.Fatalf("the merge commit has %d parent(s), want 2", n-1)
	}
	msg, _ := sbGit.Output(f.ctx, f.box.Bare, "log", "-1", "--format=%B", "main")
	if !strings.Contains(msg, "kept both sides in all three files") {
		t.Fatalf("the summary is not in the commit:\n%s", msg)
	}
	if _, ok := readMainFile(t, f, conductor.SummaryFile); ok {
		t.Fatal("the summary file reached main")
	}
	if during.State != controlplane.RoleWorking || !strings.Contains(during.Activity, "editing files") {
		t.Fatalf("the merger's state during the run: %+v", during)
	}
}

func TestAnAgentThatLeavesMarkersIsRefused(t *testing.T) {
	pin := "agt002"
	f := newConflictFixture(t, pin)
	client, events := eventRecordingControl(t)
	before := f.mainSHA(t)
	m := jobMerger(f, pin, nil)
	m.Control, m.PIN = client, pin
	m.Agent = (&editingAgent{edit: func(string) error { return nil }}).run
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if f.mainSHA(t) != before || len(events.of(controlplane.EventMergeRefused)) != 1 {
		t.Fatalf("main moved or the branch was not refused")
	}
}

func TestAnAgentThatRunsOutOfTimeIsRefusedAndMainIsUnchanged(t *testing.T) {
	defer conductor.SetAgentTimeout(200 * time.Millisecond)()
	pin := "agt003"
	f := newConflictFixture(t, pin)
	client, events := eventRecordingControl(t)
	before := f.mainSHA(t)
	m := jobMerger(f, pin, nil)
	m.Control, m.PIN = client, pin
	m.Agent = func(ctx context.Context, dir, _ string, _ func(string)) error {
		_ = resolveMarkers(dir, "app.txt")
		<-ctx.Done()
		return ctx.Err()
	}
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if f.mainSHA(t) != before || len(events.of(controlplane.EventMergeRefused)) != 1 {
		t.Fatalf("main moved or the branch was not refused")
	}
}

func TestAnAgentWhoseSandboxDoesNotStartLeavesTheBranchForTextModeNextTick(t *testing.T) {
	pin := "agt004"
	f := newConflictFixture(t, pin)
	client, events := eventRecordingControl(t)
	agent := &editingAgent{edit: func(string) error {
		return &harness.NoSandboxError{Harness: harness.Claude, Why: "bwrap: no user namespaces"}
	}}
	textCalls := 0
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		textCalls++
		return resolveAll(dir, conflicted), nil
	})
	m.Control, m.PIN, m.Agent = client, pin, agent.run
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if textCalls != 0 {
		t.Fatal("the job switched to text mode partway through")
	}
	if len(events.of(controlplane.EventMergeRefused)) != 0 {
		t.Fatal("the member's branch was refused for the conductor's sandbox")
	}
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if agent.calls != 1 || textCalls != 1 {
		t.Fatalf("agent calls %d, text calls %d", agent.calls, textCalls)
	}
	if got, _ := readMainFile(t, f, "app.txt"); got != "resolved line\n" {
		t.Fatalf("app.txt = %q", got)
	}
}

func TestNoSandboxSettingsMeansTextMode(t *testing.T) {
	c := harness.Fake(func(context.Context, string, string) (string, error) { return "", nil })
	if conductor.HarnessJobAgent(context.Background(), c) != nil {
		t.Fatal("a harness club can't sandbox got the agent mode")
	}
}

func TestTheAgentFixesAnErrorAcrossTwoFilesInOneCommit(t *testing.T) {
	host, logs, _, _ := watcherFixture(t, "agt005")
	c := &triggerClock{t: time.Unix(1700000000, 0)}
	seed := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(context.Background(), "", "clone", host.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", "agt005").EnvVars()}
	writeCommitPush(t, context.Background(), sc, seed, "lib.js", "export const greet = () => 'hi'\n", "add lib", "main")
	writeCommitPush(t, context.Background(), sc, seed, "page.js", "import { hello } from './lib'\n", "use lib", "main")

	agent := &editingAgent{}
	agent.edit = func(dir string) error {
		if err := os.WriteFile(filepath.Join(dir, "lib.js"), []byte("export const hello = () => 'hi'\n"), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "page.js"), []byte("import { hello } from './lib.js'\n"), 0o644); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, conductor.SummaryFile), []byte("renamed greet to hello\n"), 0o644)
	}
	fixCalls := 0
	w := &conductor.ErrorWatcher{
		Host: host, Logs: logs, ID: sbGit.SessionIdentity("conductor", "agt005"),
		Settle: time.Second, Now: c.now, Agent: agent.run,
		Fix: func(context.Context, string, map[string]string) (string, string, error) {
			fixCalls++
			return "", "", nil
		},
	}
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "SyntaxError: The requested module './lib' does not provide an export named 'hello'")
	for i := 0; i < 2; i++ {
		if err := w.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		c.add(2 * time.Second)
	}
	if agent.calls != 1 || fixCalls != 0 {
		t.Fatalf("agent calls %d, text fix calls %d", agent.calls, fixCalls)
	}
	for _, want := range []string{"does not provide an export named", "use lib", "page.js"} {
		if !strings.Contains(agent.prompts[0], want) {
			t.Errorf("the prompt lacks %q:\n%s", want, agent.prompts[0])
		}
	}
	files, _ := sbGit.Output(context.Background(), host.Bare, "show", "--name-only", "--format=%s", "main")
	if !strings.Contains(files, "error-watcher: renamed greet to hello") || !strings.Contains(files, "lib.js") || !strings.Contains(files, "page.js") {
		t.Fatalf("the last commit on main:\n%s", files)
	}
}

func TestTheTextMergerIsGivenALinkedDocOnce(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("UNIQUE-AGENTS-TEXT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("AGENTS.md", filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("<<<<<<< x\na\n=======\nb\n>>>>>>> y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var prompt string
	resolve := conductor.HarnessResolver(harness.Fake(func(_ context.Context, _, user string) (string, error) {
		prompt = user
		return "a\n", nil
	}))
	if _, err := resolve(context.Background(), dir, "client/a", "", []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(prompt, "UNIQUE-AGENTS-TEXT"); n != 1 {
		t.Fatalf("AGENTS.md's text is in the prompt %d times", n)
	}
}
