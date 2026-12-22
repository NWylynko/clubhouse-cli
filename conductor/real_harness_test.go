package conductor_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/logx"
)

func realAgent(t *testing.T) (string, *harness.Client) {
	t.Helper()
	name := os.Getenv("CLUB_REAL_AGENT")
	if name == "" {
		name = "claude"
	}
	brain := harness.Lookup(name, "")
	if brain == nil {
		t.Skipf("%s is not installed", name)
	}
	if l := harness.CheckLogin(context.Background(), harness.Name(name)); l.State != harness.LoggedIn {
		t.Skipf("%s is not signed in (%s)", name, l.Fix())
	}
	return name, brain
}

func TestRealHarnessResolvesConflict(t *testing.T) {
	if os.Getenv("CLUB_REAL_HARNESS") == "" {
		t.Skip("set CLUB_REAL_HARNESS=1 to run against the installed harness CLI (makes a real model call)")
	}
	name, brain := realAgent(t)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	pin := "realh1"

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)

	base := "export function greet(name) {\n  return `Hello, ${name}!`;\n}\n"
	seedID := sbGit.SessionIdentity("host", pin)
	seed := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: seedID.EnvVars()}
	writeCommitPush(t, ctx, sc, seed, "greet.js", base, "seed greet.js", "main")

	aliceID := sbGit.SessionIdentity("alice", pin)
	alice := filepath.Join(t.TempDir(), "alice")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, alice); err != nil {
		t.Fatal(err)
	}
	ac := &sbGit.Cmd{Dir: alice, Env: aliceID.EnvVars()}
	if err := ac.Run(ctx, "checkout", "-B", "client/alice", "origin/main"); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, ctx, ac, alice, "greet.js",
		"export function greet(name) {\n  return `Hey there, ${name}! 👋`;\n}\n",
		"alice: friendlier greeting", "client/alice")

	writeCommitPush(t, ctx, sc, seed, "greet.js",
		"export function greet(name) {\n  return `Welcome, ${name}.`;\n}\n",
		"main: formal greeting", "main")

	merger := &conductor.Merger{
		Host:    box,
		ID:      sbGit.SessionIdentity("conductor", pin),
		Resolve: conductor.HarnessResolver(brain),
	}
	for i := 0; i < 4; i++ {
		if err := merger.Tick(ctx); err != nil {
			t.Fatalf("merger tick (harness %q): %v", name, err)
		}
		ahead, _ := box.BranchesAheadOfMain(ctx)
		if len(ahead) == 0 {
			break
		}
	}

	if merger.HarnessCalls.Load() == 0 {
		t.Fatal("merger never invoked the harness — the conflict didn't reach the agent")
	}
	body := readMain(ctx, t, box, "greet.js")
	if strings.Contains(body, "<<<<<<<") {
		t.Fatalf("harness left conflict markers:\n%s", body)
	}
	t.Logf("harness %q resolved the conflict (%d call). Result:\n%s", name, merger.HarnessCalls.Load(), body)
}

func TestRealHarnessScaffoldsFromABrief(t *testing.T) {
	if os.Getenv("CLUB_REAL_HARNESS") == "" {
		t.Skip("set CLUB_REAL_HARNESS=1 to run against the installed harness CLI (makes a real model call)")
	}
	name, brain := realAgent(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	pin := "reals1"
	host, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close(ctx)
	brief := "a single-page static website with an index.html and a style.css, no build step"
	if b := os.Getenv("CLUB_REAL_BRIEF"); b != "" {
		brief = b
	}
	if err := conductor.WriteBrief(ctx, host, sbGit.SessionIdentity("host", pin), brief); err != nil {
		t.Fatal(err)
	}

	lines := logLines(t)
	early := agentOutputBeforeExit(t)
	board := &conductor.StateBoard{}
	setup := &conductor.Setup{
		Host: host, ID: sbGit.SessionIdentity("conductor", pin),
		Agent: early.wrap(conductor.HarnessScaffolder(brain)), Harness: name, States: board,
	}
	sampled := make(chan []string, 1)
	stop := make(chan struct{})
	go func() {
		seen := map[string]bool{}
		var order []string
		for {
			select {
			case <-stop:
				sampled <- order
				return
			default:
			}
			if a := board.Snapshot()[conductor.RoleSetup].Activity; a != "" && !seen[a] {
				seen[a], order = true, append(order, a)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()

	err = setup.Tick(ctx)
	close(stop)
	activities := <-sampled
	if err != nil {
		t.Fatalf("real %s scaffold: %v", name, err)
	}
	if name == string(harness.Codex) {
		n := early.count()
		if n == 0 {
			t.Fatalf("harness %q printed nothing until it exited — the argv is asking for a format that buffers until exit", name)
		}
		t.Logf("harness %q printed %d line(s) while it was still running", name, n)
	} else {
		if len(activities) < 2 {
			t.Fatalf("harness %q reported no progress while it worked (%d activities: %v) — "+
				"the argv is asking for a format that buffers until exit", name, len(activities), activities)
		}
		t.Logf("harness %q reported %d activities: %v", name, len(activities), activities)
	}

	files := mainFiles(t, host)
	if !has(files, ".club/setup.done") {
		t.Fatalf("no done-marker after a real scaffold: %v", files)
	}
	project := 0
	for _, p := range files {
		if !strings.HasPrefix(p, ".club/") && p != "README.md" && p != ".gitignore" {
			project++
		}
		if strings.HasPrefix(p, "node_modules/") {
			t.Fatalf("real scaffold committed dependencies: %s", p)
		}
	}
	if project == 0 {
		t.Fatalf("harness %q scaffolded nothing: %v", name, files)
	}
	t.Logf("harness %q scaffolded %d file(s): %v", name, project, files)
	for _, want := range strings.Fields(os.Getenv("CLUB_REAL_EXPECT")) {
		if !has(files, want) {
			t.Fatalf("harness %q did not land %s: %v", name, want, files)
		}
	}
	if has(files, ".grok/sandbox.toml") {
		t.Fatalf("club's grok profile was committed: %v", files)
	}
	if os.Getenv("CLUB_REAL_SANDBOX") != "" {
		for _, l := range lines() {
			if strings.HasPrefix(l, "warn setup:") && strings.Contains(l, "sandbox") {
				t.Fatalf("setup ran without its sandbox: %s", l)
			}
		}
		t.Logf("setup ran in %s's own sandbox", name)
	}
}

type earlyOutput struct {
	mu      sync.Mutex
	start   time.Time
	seen    []time.Time
	counted int
}

func agentOutputBeforeExit(t *testing.T) *earlyOutput {
	t.Helper()
	e := &earlyOutput{}
	t.Cleanup(logx.AddSink(func(ts time.Time, level, component, _ string) {
		if level != "info" || component != "setup" {
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if !e.start.IsZero() {
			e.seen = append(e.seen, ts)
		}
	}))
	return e
}

func (e *earlyOutput) wrap(agent conductor.Scaffolder) conductor.Scaffolder {
	return func(ctx context.Context, dir, prompt string, onActivity func(string)) error {
		e.mu.Lock()
		e.start, e.seen = time.Now(), nil
		e.mu.Unlock()
		err := agent(ctx, dir, prompt, onActivity)
		e.mu.Lock()
		defer e.mu.Unlock()
		exit := time.Now()
		for _, ts := range e.seen {
			if exit.Sub(ts) >= time.Second {
				e.counted++
			}
		}
		e.start, e.seen = time.Time{}, nil
		return err
	}
}

func (e *earlyOutput) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.counted
}

func writeCommitPush(t *testing.T, ctx context.Context, c *sbGit.Cmd, dir, rel, body, msg, branch string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", rel}, {"commit", "-m", msg}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if err := c.Run(ctx, "push", "origin", "HEAD:"+branch); err != nil {
		t.Fatalf("push %s: %v", branch, err)
	}
}

func readMain(ctx context.Context, t *testing.T, box *canonical.Host, rel string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "read")
	if err := sbGit.Run(ctx, "", "clone", "--branch", "main", box.Bare, dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
