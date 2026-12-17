package conductor_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func newCanonical(t *testing.T, pin, brief string) *canonical.Host {
	t.Helper()
	gittest.RequireBin(t)
	ctx := context.Background()
	h, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close(context.Background()) })
	if brief != "" {
		if err := conductor.WriteBrief(ctx, h, sbGit.SessionIdentity("host", pin), brief); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func mainFiles(t *testing.T, h *canonical.Host) []string {
	t.Helper()
	out, err := sbGit.Output(context.Background(), h.Bare, "ls-tree", "-r", "--name-only", "main")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			paths = append(paths, l)
		}
	}
	return paths
}

func canonicalMainFile(t *testing.T, h *canonical.Host, path string) string {
	t.Helper()
	out, err := sbGit.Output(context.Background(), h.Bare, "show", "main:"+path)
	if err != nil {
		t.Fatalf("read %s from main: %v", path, err)
	}
	return out
}

func has(paths []string, want string) bool {
	for _, p := range paths {
		if p == want {
			return true
		}
	}
	return false
}

func TestBriefIsReadFromCanonicalMain(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "brief1", "")
	calls := 0
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "brief1"),
		Agent: func(_ context.Context, _, _ string, _ func(string)) error { calls++; return nil },
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("tick with no brief: %v", err)
	}
	if calls != 0 {
		t.Fatalf("a session with no brief cost %d harness turn(s)", calls)
	}

	if err := conductor.WriteBrief(ctx, h, sbGit.SessionIdentity("host", "brief1"), "a plant tracker"); err != nil {
		t.Fatal(err)
	}
	var sawPrompt string
	s.Agent = func(_ context.Context, _, prompt string, _ func(string)) error {
		calls++
		sawPrompt = prompt
		return nil
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("tick with a brief: %v", err)
	}
	if calls != 1 {
		t.Fatalf("harness turns = %d, want 1", calls)
	}
	if !strings.Contains(sawPrompt, "a plant tracker") {
		t.Fatalf("the role did not act on the brief; prompt=%q", sawPrompt)
	}
	if !strings.Contains(sawPrompt, "3000") {
		t.Fatalf("setup prompt must tell the agent to bind the dev server on port 3000:\n%s", sawPrompt)
	}
}

func TestSetupScaffoldsOntoMainOnce(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "scaf01", "nextjs app with tailwind")
	calls := 0
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "scaf01"),
		Agent: func(_ context.Context, dir, _ string, _ func(string)) error {
			calls++
			write(t, dir, "package.json", `{"scripts":{"dev":"next dev"}}`)
			write(t, dir, "app/page.tsx", "export default function Page(){return null}\n")
			write(t, dir, "package-lock.json", "{}\n")
			return nil
		},
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("first tick: %v", err)
	}
	files := mainFiles(t, h)
	for _, want := range []string{"package.json", "app/page.tsx", "package-lock.json", ".club/setup.done", ".club/runtime.env"} {
		if !has(files, want) {
			t.Fatalf("main is missing %s after scaffold: %v", want, files)
		}
	}
	if env := canonicalMainFile(t, h, ".club/runtime.env"); !strings.Contains(env, "PORT=3000") {
		t.Fatalf("runtime.env must declare the box dev port:\n%s", env)
	}
	before := mainSHA(t, h)

	if err := s.Tick(ctx); err != nil {
		t.Fatalf("second tick: %v", err)
	}
	if calls != 1 {
		t.Fatalf("the agent ran %d times — the role must scaffold exactly once", calls)
	}
	if after := mainSHA(t, h); after != before {
		t.Fatalf("main moved on the second tick (%s → %s)", before, after)
	}
}

func TestSeededRepoIsAdaptedNotReplaced(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "adapt1", "")
	seedProject(t, h, "adapt1")
	if err := conductor.WriteBrief(ctx, h, sbGit.SessionIdentity("host", "adapt1"), "add a dark mode toggle"); err != nil {
		t.Fatal(err)
	}

	var sawPrompt string
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "adapt1"),
		Agent: func(_ context.Context, dir, prompt string, _ func(string)) error {
			sawPrompt = prompt
			write(t, dir, "src/theme.ts", "export const dark = true\n")
			return nil
		},
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("adapt tick: %v", err)
	}
	if !strings.Contains(strings.ToLower(sawPrompt), "existing project") {
		t.Fatalf("adapt prompt does not guard the brought repo:\n%s", sawPrompt)
	}
	files := mainFiles(t, h)
	for _, want := range []string{"src/app.ts", "package.json", "src/theme.ts"} {
		if !has(files, want) {
			t.Fatalf("adapt lost or skipped %s: %v", want, files)
		}
	}
	if body := canonicalMainFile(t, h, "src/app.ts"); !strings.Contains(body, "the human's own code") {
		t.Fatalf("adapt rewrote a file the brief does not reach: %q", body)
	}
}

func TestSeededRepoWithNoBriefIsNeverTouched(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "seed01", "")
	seedProject(t, h, "seed01")
	before := mainSHA(t, h)

	calls := 0
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "seed01"),
		Agent: func(_ context.Context, _, _ string, _ func(string)) error { calls++; return nil },
	}
	for i := 0; i < 3; i++ {
		if err := s.Tick(ctx); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}
	if calls != 0 {
		t.Fatalf("a seeded repo with no brief cost %d harness turn(s)", calls)
	}
	if after := mainSHA(t, h); after != before {
		t.Fatalf("a seeded repo with no brief was committed to (%s → %s)", before, after)
	}
}

func TestSetupFailureLeavesMainUntouchedAndRetriesNextTick(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "fail01", "a website")
	before := mainSHA(t, h)

	calls := 0
	now := time.Now()
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "fail01"),
		Agent: func(_ context.Context, dir, _ string, _ func(string)) error {
			calls++
			write(t, dir, "half-written.txt", "partial\n")
			return errNope
		},
		Now: func() time.Time { return now },
	}
	if err := s.Tick(ctx); err == nil {
		t.Fatal("a failing agent must surface an error")
	}
	if after := mainSHA(t, h); after != before {
		t.Fatalf("main moved despite the failure (%s → %s)", before, after)
	}
	if has(mainFiles(t, h), ".club/setup.done") {
		t.Fatal("a failed scaffold wrote the done-marker — it would never retry")
	}
	if err := s.Tick(ctx); err != nil || calls != 1 {
		t.Fatalf("a tick inside the backoff ran the agent again (calls=%d, err=%v)", calls, err)
	}
	now = now.Add(11 * time.Second)
	if err := s.Tick(ctx); err == nil {
		t.Fatal("the tick after the backoff should retry and fail again")
	}
	if calls != 2 {
		t.Fatalf("agent calls = %d, want 2 (the role must retry)", calls)
	}
}

func TestScaffoldNeverCommitsDependencies(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "deps01", "vite app")
	s := &conductor.Setup{
		Host: h, ID: sbGit.SessionIdentity("conductor", "deps01"),
		Agent: func(_ context.Context, dir, _ string, _ func(string)) error {
			write(t, dir, "package.json", `{"scripts":{"dev":"vite"}}`)
			write(t, dir, "node_modules/.package-lock.json", "{}\n")
			if err := os.MkdirAll(filepath.Join(dir, "node_modules", "big"), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "node_modules", "big", "blob.bin"),
				make([]byte, 5<<20), 0o644)
		},
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	files := mainFiles(t, h)
	for _, p := range files {
		if strings.HasPrefix(p, "node_modules/") {
			t.Fatalf("dependencies were committed: %s", p)
		}
	}
	if !has(files, ".gitignore") {
		t.Fatalf("no .gitignore committed alongside the scaffold: %v", files)
	}
	if ig := canonicalMainFile(t, h, ".gitignore"); !strings.Contains(ig, "node_modules") {
		t.Fatalf(".gitignore does not cover node_modules:\n%s", ig)
	}
}

func TestNoHarnessDisablesTheRoleWithoutFailingTheSession(t *testing.T) {
	ctx := context.Background()
	h := newCanonical(t, "nohar1", "a website")
	before := mainSHA(t, h)
	s := &conductor.Setup{Host: h, ID: sbGit.SessionIdentity("conductor", "nohar1")}
	for i := 0; i < 2; i++ {
		if err := s.Tick(ctx); err != nil {
			t.Fatalf("tick %d must not fail the session: %v", i, err)
		}
	}
	if after := mainSHA(t, h); after != before {
		t.Fatalf("main moved with no harness (%s → %s)", before, after)
	}
}

var errNope = &setupTestErr{}

type setupTestErr struct{}

func (*setupTestErr) Error() string { return "harness exploded" }

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mainSHA(t *testing.T, h *canonical.Host) string {
	t.Helper()
	out, err := sbGit.Output(context.Background(), h.Bare, "rev-parse", "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func seedProject(t *testing.T, h *canonical.Host, pin string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	if err := sbGit.Run(ctx, "", "clone", "--branch", "main", h.Bare, filepath.Join(tmp, "seed")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(tmp, "seed")
	write(t, dir, "package.json", `{"name":"brought-along"}`)
	write(t, dir, "src/app.ts", "// the human's own code\n")
	c := &sbGit.Cmd{Dir: dir, Env: sbGit.SessionIdentity("someone", pin).EnvVars()}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "seed my project"}, {"push", "origin", "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("seed %v: %v", args, err)
		}
	}
}
