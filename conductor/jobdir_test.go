package conductor_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func jobMerger(f *conflictFixture, pin string, resolve conductor.ConflictResolver) *conductor.Merger {
	return &conductor.Merger{Host: f.box, ID: sbGit.SessionIdentity("conductor", pin), Harness: "claude", Resolve: resolve}
}

func resolveAll(dir string, conflicted []string) map[string]string {
	out := map[string]string{}
	for _, p := range conflicted {
		out[p] = "resolved line\n"
	}
	return out
}

func readMainFile(t *testing.T, f *conflictFixture, rel string) (string, bool) {
	t.Helper()
	out, err := sbGit.Output(f.ctx, f.box.Bare, "show", "main:"+rel)
	return out, err == nil
}

func TestTheConductorsCheckoutHoldsNoMarkersWhileAConflictIsResolved(t *testing.T) {
	pin := "job001"
	f := newConflictFixture(t, pin)
	var during string
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		if dir == f.box.Work {
			t.Errorf("the resolver was handed the conductor's own checkout")
		}
		body, _ := os.ReadFile(filepath.Join(f.box.Work, "app.txt"))
		during = string(body)
		status, _ := sbGit.Output(f.ctx, f.box.Work, "status", "--porcelain")
		if strings.TrimSpace(status) != "" {
			t.Errorf("the conductor's checkout is not clean during the resolve:\n%s", status)
		}
		return resolveAll(dir, conflicted), nil
	})
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(during, "<<<<<<<") {
		t.Fatalf("the conductor's checkout held conflict markers during the resolve:\n%s", during)
	}
	if got, _ := readMainFile(t, f, "app.txt"); got != "resolved line\n" {
		t.Fatalf("main app.txt = %q", got)
	}
	parents, _ := sbGit.Output(f.ctx, f.box.Bare, "rev-list", "--parents", "-n1", "main")
	if n := len(strings.Fields(parents)); n != 3 {
		t.Fatalf("the merge commit has %d parent(s), want 2", n-1)
	}
}

func TestAResolverThatLeavesMarkersIsRefusedAndMainIsUnchanged(t *testing.T) {
	pin := "job002"
	f := newConflictFixture(t, pin)
	client, events := eventRecordingControl(t)
	before := f.mainSHA(t)
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		out := map[string]string{}
		for _, p := range conflicted {
			out[p] = "<<<<<<< ours\nmain line\n=======\nalice line\n>>>>>>> theirs\n"
		}
		return out, nil
	})
	m.Control, m.PIN = client, pin
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.mainSHA(t); got != before {
		t.Fatalf("main moved to %s", got)
	}
	if n := len(events.of(controlplane.EventMergeRefused)); n != 1 {
		t.Fatalf("want one merge.refused, got %d", n)
	}
}

func TestAResolverTouchingClubFilesHasThemPutBack(t *testing.T) {
	pin := "job003"
	f := newConflictFixture(t, pin)
	if err := os.MkdirAll(filepath.Join(f.seed, ".club"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, f.ctx, f.sc, f.seed, ".club/run.json", "{\"dev\":\"vite\"}\n", "run config", "main")
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		if err := os.WriteFile(filepath.Join(dir, ".club", "run.json"), []byte("{}\n"), 0o644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, ".club", "new.txt"), []byte("x\n"), 0o644); err != nil {
			return nil, err
		}
		return resolveAll(dir, conflicted), nil
	})
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := readMainFile(t, f, "app.txt"); got != "resolved line\n" {
		t.Fatalf("the merge did not land: app.txt = %q", got)
	}
	if got, _ := readMainFile(t, f, ".club/run.json"); got != "{\"dev\":\"vite\"}\n" {
		t.Fatalf(".club/run.json = %q, want it put back", got)
	}
	if _, ok := readMainFile(t, f, ".club/new.txt"); ok {
		t.Fatal(".club/new.txt reached main")
	}
}

func TestAResolverChangingTooManyOtherFilesIsRefused(t *testing.T) {
	pin := "job004"
	f := newConflictFixture(t, pin)
	before := f.mainSHA(t)
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		for i := 0; i < 11; i++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("extra%d.txt", i)), []byte("x\n"), 0o644); err != nil {
				return nil, err
			}
		}
		return resolveAll(dir, conflicted), nil
	})
	logs := captureRefuseLog(t)
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.mainSHA(t); got != before {
		t.Fatalf("main moved to %s", got)
	}
	if !strings.Contains(logs.String(), "changed 11 files beyond") {
		t.Fatalf("the refusal does not say why:\n%s", logs.String())
	}
}

func TestAFewExtraFilesAreAllowedAndNamedInTheCommit(t *testing.T) {
	pin := "job005"
	f := newConflictFixture(t, pin)
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		if err := os.WriteFile(filepath.Join(dir, "caller.txt"), []byte("uses the new line\n"), 0o644); err != nil {
			return nil, err
		}
		return resolveAll(dir, conflicted), nil
	})
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := readMainFile(t, f, "caller.txt"); got != "uses the new line\n" {
		t.Fatalf("caller.txt = %q", got)
	}
	msg, err := sbGit.Output(f.ctx, f.box.Bare, "log", "-1", "--format=%B", "main")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "Also changed: caller.txt") {
		t.Fatalf("commit message:\n%q", msg)
	}
}

func TestMainMovingCleanlyDuringAResolveIsMergedWithoutAskingAgain(t *testing.T) {
	pin := "job006"
	f := newConflictFixture(t, pin)
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		writeCommitPush(t, f.ctx, f.sc, f.seed, "other.txt", "landed meanwhile\n", "meanwhile", "main")
		return resolveAll(dir, conflicted), nil
	})
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if n := m.HarnessCalls.Load(); n != 1 {
		t.Fatalf("resolver called %d times, want 1", n)
	}
	if got, _ := readMainFile(t, f, "app.txt"); got != "resolved line\n" {
		t.Fatalf("app.txt = %q", got)
	}
	if got, _ := readMainFile(t, f, "other.txt"); got != "landed meanwhile\n" {
		t.Fatalf("other.txt = %q", got)
	}
}

func TestMainMovingIntoTheSameLinesDuringAResolveIsRetriedNextTick(t *testing.T) {
	pin := "job007"
	f := newConflictFixture(t, pin)
	client, events := eventRecordingControl(t)
	calls := 0
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		calls++
		if calls == 1 {
			writeCommitPush(t, f.ctx, f.sc, f.seed, "app.txt", "main moved again\n", "meanwhile", "main")
		}
		return resolveAll(dir, conflicted), nil
	})
	m.Control, m.PIN = client, pin
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := readMainFile(t, f, "app.txt"); got != "main moved again\n" {
		t.Fatalf("a result that no longer merges reached main: %q", got)
	}
	if n := len(events.of(controlplane.EventMergeRefused)); n != 0 {
		t.Fatalf("the branch was refused; it should be tried again")
	}
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("resolver called %d times, want 2", calls)
	}
	if got, _ := readMainFile(t, f, "app.txt"); got != "resolved line\n" {
		t.Fatalf("app.txt = %q after the retry", got)
	}
}

func TestATextResolverThatHangsIsStopped(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	pin := "job008"
	f := newConflictFixture(t, pin)
	m := jobMerger(f, pin, func(ctx context.Context, _, _, _ string, _ []string) (map[string]string, error) {
		dl, ok := ctx.Deadline()
		if !ok || time.Until(dl) > 2*time.Minute {
			t.Errorf("the resolver has no time limit of 2 minutes or less")
		}
		return nil, ctx.Err()
	})
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAWatcherFixLandsFromAFreshCheckoutAndAMainThatMovedIsNotBanked(t *testing.T) {
	host, logs, _, _ := watcherFixture(t, "job009")
	c := &triggerClock{t: time.Unix(1700000000, 0)}
	seed := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(context.Background(), "", "clone", host.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", "job009").EnvVars()}
	writeCommitPush(t, context.Background(), sc, seed, "page.txt", "broken\n", "seed", "main")

	calls := 0
	w := &conductor.ErrorWatcher{
		Host: host, Logs: logs, ID: sbGit.SessionIdentity("conductor", "job009"),
		Settle: time.Second, Cooldown: time.Minute, Now: c.now,
		Fix: func(ctx context.Context, _ string, files map[string]string) (string, string, error) {
			calls++
			if calls == 1 {
				writeCommitPush(t, ctx, sc, seed, "page.txt", "someone else's fix\n", "meanwhile", "main")
			}
			if files["page.txt"] != "broken\n" {
				t.Errorf("the fixer saw page.txt = %q", files["page.txt"])
			}
			return "page.txt", "fixed\n", nil
		},
	}
	tick := func() {
		t.Helper()
		if err := w.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
	}
	burst := func() {
		t.Helper()
		logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Error: page is broken")
		tick()
		c.add(2 * time.Second)
		tick()
	}
	burst()
	if calls != 1 {
		t.Fatalf("fixer called %d times", calls)
	}
	if out, _ := sbGit.Output(context.Background(), host.Bare, "show", "main:page.txt"); out != "someone else's fix\n" {
		t.Fatalf("main page.txt = %q", out)
	}

	writeCommitPush(t, context.Background(), sc, seed, "page.txt", "broken\n", "broken again", "main")
	burst()
	if calls != 1 {
		t.Fatal("the cooldown did not hold after main moved")
	}
	c.add(time.Minute)
	burst()
	if calls != 2 {
		t.Fatalf("the same error was not looked at again after the cooldown: %d call(s)", calls)
	}
	if out, _ := sbGit.Output(context.Background(), host.Bare, "show", "main:page.txt"); out != "fixed\n" {
		t.Fatalf("main page.txt = %q", out)
	}
}

func TestTheErrorWatcherDoesNotHoldUpTheMerger(t *testing.T) {
	d := newLateDev(t, "job010")
	for _, r := range d.fleet.Roles {
		if _, ok := r.(*conductor.ErrorWatcher); ok {
			t.Fatal("the error-watcher is waited on every tick, so a slow fix holds up merges")
		}
	}
}

func TestAResolverWritingALargeExtraFileIsRefused(t *testing.T) {
	pin := "job011"
	f := newConflictFixture(t, pin)
	before := f.mainSHA(t)
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		big, err := os.Create(filepath.Join(dir, "dump.bin"))
		if err != nil {
			return nil, err
		}
		if err := big.Truncate(41 << 20); err != nil {
			return nil, err
		}
		if err := big.Close(); err != nil {
			return nil, err
		}
		return resolveAll(dir, conflicted), nil
	})
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.mainSHA(t); got != before {
		t.Fatalf("main moved to %s", got)
	}
}

func TestABigIncomingBranchStillMergesThroughTheResolver(t *testing.T) {
	pin := "job012"
	f := newConflictFixture(t, pin)
	big, err := os.Create(filepath.Join(f.alice, "assets.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := big.Truncate(41 << 20); err != nil {
		t.Fatal(err)
	}
	if err := big.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.ac.Run(f.ctx, "add", "assets.bin"); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, f.ctx, f.ac, f.alice, "app.txt", "alice line again\n", "alice adds assets", "client/alice")
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		return resolveAll(dir, conflicted), nil
	})
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := readMainFile(t, f, "assets.bin"); !ok {
		t.Fatal("a big file the branch brought in kept the branch out of main")
	}
}

func TestTheJobDoesNotDependOnTheConductorsCheckoutOnceMade(t *testing.T) {
	pin := "job013"
	f := newConflictFixture(t, pin)
	m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		objects := filepath.Join(f.box.Work, ".git", "objects")
		if err := os.RemoveAll(objects); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(objects, 0o755); err != nil {
			return nil, err
		}
		return resolveAll(dir, conflicted), nil
	})
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := readMainFile(t, f, "app.txt"); got != "resolved line\n" {
		t.Fatalf("app.txt = %q", got)
	}
}
