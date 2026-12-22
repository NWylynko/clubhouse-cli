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
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/session"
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

func addConflict(t *testing.T, f *conflictFixture, path string) {
	t.Helper()
	writeCommitPush(t, f.ctx, f.ac, f.alice, path, "alice "+path+"\n", "alice "+path, "client/alice")
	writeCommitPush(t, f.ctx, f.sc, f.seed, path, "main "+path+"\n", "main "+path, "main")
}

func TestTheTextLimitIsPerModelCallSoManySlowFilesStillMerge(t *testing.T) {
	w := newFakeWorld(t, "claude")
	t.Cleanup(conductor.SetTextTimeout(1500 * time.Millisecond))
	t.Setenv("FAKE_DELAY", "0.7")
	t.Setenv("FAKE_REPLY", "resolved line")
	pin := "job008"
	f := newConflictFixture(t, pin)
	addConflict(t, f, "b.txt")
	addConflict(t, f, "c.txt")
	before := f.mainSHA(t)
	m := jobMerger(f, pin, conductor.HarnessResolver(&harness.Client{Name: harness.Claude, Bin: w.bin}))
	start := time.Now()
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 2*time.Second {
		t.Fatalf("three calls took %v; the test needs them to add up to more than the limit", took)
	}
	if f.mainSHA(t) == before {
		t.Fatal("three files that each resolve within the limit were not merged")
	}
	for _, p := range []string{"app.txt", "b.txt", "c.txt"} {
		if got, _ := readMainFile(t, f, p); got != "resolved line\n" {
			t.Fatalf("%s = %q", p, got)
		}
	}
}

func TestAModelCallOverTheTextLimitIsStopped(t *testing.T) {
	w := newFakeWorld(t, "claude")
	t.Cleanup(conductor.SetTextTimeout(300 * time.Millisecond))
	t.Setenv("FAKE_DELAY", "2")
	pin := "job018"
	f := newConflictFixture(t, pin)
	before := f.mainSHA(t)
	m := jobMerger(f, pin, conductor.HarnessResolver(&harness.Client{Name: harness.Claude, Bin: w.bin}))
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if f.mainSHA(t) != before {
		t.Fatal("main moved after a call that ran out of time")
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

func TestJobsLeftBehindByAKilledClubAreClearedAndLiveOnesKept(t *testing.T) {
	pin := "job019"
	f := newConflictFixture(t, pin)
	t.Setenv("TMPDIR", t.TempDir())
	jobs := filepath.Join(session.Home(), "jobs")
	old, fresh := "club-job-old1", "club-job-new1"
	for _, d := range []string{filepath.Join(jobs, old+".git"), filepath.Join(os.TempDir(), old, "work"),
		filepath.Join(jobs, fresh+".git"), filepath.Join(os.TempDir(), fresh, "work")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stale := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(jobs, old+".git"), stale, stale); err != nil {
		t.Fatal(err)
	}
	conductor.ResetJobSweep()
	if err := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
		return resolveAll(dir, conflicted), nil
	}).Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{filepath.Join(jobs, old+".git"), filepath.Join(os.TempDir(), old)} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s from a day-old job is still there", gone)
		}
	}
	for _, kept := range []string{filepath.Join(jobs, fresh+".git"), filepath.Join(os.TempDir(), fresh)} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("a recent job's %s was removed: %v", kept, err)
		}
	}
	if got, _ := readMainFile(t, f, "app.txt"); got != "resolved line\n" {
		t.Fatalf("the merge itself did not land: %q", got)
	}
}
