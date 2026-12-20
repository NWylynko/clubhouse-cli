package conductor_test

import (
	"context"
	"fmt"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

type triggerClock struct{ t time.Time }

func (c *triggerClock) now() time.Time      { return c.t }
func (c *triggerClock) add(d time.Duration) { c.t = c.t.Add(d) }

func watcherFixture(t *testing.T, pin string) (*canonical.Host, *devserver.LogBuffer, *int, *[]string) {
	t.Helper()
	gittest.RequireBin(t)
	host, err := canonical.Create(context.Background(), filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close(context.Background()) })
	return host, &devserver.LogBuffer{}, new(int), new([]string)
}

func TestWatcherDebouncesAStderrBurstIntoOneFix(t *testing.T) {
	host, logs, calls, seen := watcherFixture(t, "debnce")
	c := &triggerClock{t: time.Unix(1700000000, 0)}

	w := &conductor.ErrorWatcher{
		Host: host, Logs: logs, ID: sbGit.SessionIdentity("conductor", "debnce"),
		Settle: 5 * time.Second, Cooldown: 60 * time.Second, Now: c.now,
		Fix: func(ctx context.Context, errLog string, files map[string]string) (string, string, error) {
			*calls++
			*seen = append(*seen, errLog)
			return "fix.txt", "patched\n", nil
		},
	}
	tick := func() {
		if err := w.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
	}

	for _, line := range []string{"Failed to compile", "  ./app/page.tsx:12:3", "  Type error: x is not assignable"} {
		logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, line)
	}
	tick()
	if *calls != 0 {
		t.Fatalf("fired before the stream settled: %d calls", *calls)
	}

	c.add(2 * time.Second)
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "  at renderPage (page.tsx:12)")
	tick()
	if *calls != 0 {
		t.Fatalf("more output must push the settle window out, not fire: %d calls", *calls)
	}

	c.add(6 * time.Second)
	tick()
	if *calls != 1 {
		t.Fatalf("expected exactly one fix for one burst, got %d", *calls)
	}
	for _, want := range []string{"Failed to compile", "Type error", "at renderPage"} {
		if !strings.Contains((*seen)[0], want) {
			t.Fatalf("fix prompt lost %q from the burst:\n%s", want, (*seen)[0])
		}
	}

	c.add(time.Second)
	tick()
	if *calls != 1 {
		t.Fatalf("a settled burst already acted on must not fire again, got %d", *calls)
	}
}

func TestWatcherIgnoresInstallNoiseStdoutAndItsOwnNarration(t *testing.T) {
	host, logs, calls, seen := watcherFixture(t, "quietw")
	c := &triggerClock{t: time.Unix(1700000000, 0)}

	w := &conductor.ErrorWatcher{
		Host: host, Logs: logs, ID: sbGit.SessionIdentity("conductor", "quietw"),
		Settle: 5 * time.Second, Cooldown: 60 * time.Second, Now: c.now,
		Fix: func(ctx context.Context, errLog string, files map[string]string) (string, string, error) {
			*calls++
			*seen = append(*seen, errLog)
			return "fix.txt", "patched\n", nil
		},
	}

	settle := func() {
		if err := w.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
		c.add(30 * time.Second)
		if err := w.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
	}

	logs.WriteLine(devserver.StreamStderr, devserver.PhaseInstall, "npm WARN ERESOLVE overriding peer dependency")
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseInstall, "12 high severity vulnerabilities")
	logs.WriteLine(devserver.StreamStdout, devserver.PhaseDev, "GET / 200 in 80ms")
	logs.WriteLine(devserver.StreamClub, devserver.PhaseDev,
		"club: dev server exited immediately 3 times in a row. Its last output:\nFailed to compile")

	settle()
	if *calls != 0 {
		t.Fatalf("watcher fired on non-product output — got %d call(s):\n%s", *calls, strings.Join(*seen, "\n---\n"))
	}

	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Failed to compile")
	settle()
	if *calls != 1 {
		t.Fatalf("expected the dev-server error to fire once, got %d", *calls)
	}
	if strings.Contains((*seen)[0], "npm WARN") || strings.Contains((*seen)[0], "GET / 200") || strings.Contains((*seen)[0], "club:") {
		t.Fatalf("fix prompt leaked non-product output:\n%s", (*seen)[0])
	}
}

func TestWatcherCooldownAndFingerprintDedup(t *testing.T) {
	host, logs, calls, _ := watcherFixture(t, "cooldn")
	c := &triggerClock{t: time.Unix(1700000000, 0)}

	n := 0
	w := &conductor.ErrorWatcher{
		Host: host, Logs: logs, ID: sbGit.SessionIdentity("conductor", "cooldn"),
		Settle: 5 * time.Second, Cooldown: 60 * time.Second, Now: c.now,
		Fix: func(ctx context.Context, errLog string, files map[string]string) (string, string, error) {
			*calls++
			n++
			return fmt.Sprintf("fix%d.txt", n), "patched\n", nil
		},
	}
	settle := func() {
		if err := w.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
		c.add(10 * time.Second)
		if err := w.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
	}

	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Module not found: Can't resolve './alpha'")
	settle()
	if *calls != 1 {
		t.Fatalf("first error should fix, got %d", *calls)
	}

	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Module not found: Can't resolve './beta'")
	settle()
	if *calls != 1 {
		t.Fatalf("cooldown must suppress a second fix, got %d", *calls)
	}

	c.add(90 * time.Second)
	if err := w.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if *calls != 2 {
		t.Fatalf("a distinct error should fix once the cooldown expires, got %d", *calls)
	}

	c.add(300 * time.Second)
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Module not found: Can't resolve './beta'")
	settle()
	if *calls != 2 {
		t.Fatalf("a repeat of an already-fixed error must not re-fire, got %d", *calls)
	}
}

func TestUnhealthyDevServerTriggersAFixWithSilentLogs(t *testing.T) {
	host, logs, calls, seen := watcherFixture(t, "health")
	c := &triggerClock{t: time.Unix(1700000000, 0)}

	down := true
	w := &conductor.ErrorWatcher{
		Host: host, Logs: logs, ID: sbGit.SessionIdentity("conductor", "health"),
		Settle: 5 * time.Second, Cooldown: 60 * time.Second, Now: c.now,
		HealthStreak: 3,
		Health: func(ctx context.Context) error {
			if down {
				return fmt.Errorf("dial tcp 127.0.0.1:3000: connect: connection refused")
			}
			return nil
		},
		Fix: func(ctx context.Context, errLog string, files map[string]string) (string, string, error) {
			*calls++
			*seen = append(*seen, errLog)
			return "fix.txt", "patched\n", nil
		},
	}
	tick := func() {
		c.add(2 * time.Second)
		if err := w.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
	}

	down = false
	tick()
	c.add(3 * time.Minute)
	down = true
	tick()
	tick()
	if *calls != 0 {
		t.Fatalf("a brief unhealthy blip (a Reload) must not fire, got %d", *calls)
	}
	tick()
	if *calls != 1 {
		t.Fatalf("a sustained unhealthy dev server must fire, got %d", *calls)
	}
	if !strings.Contains((*seen)[0], "connection refused") {
		t.Fatalf("the fixer must be told why it is unhealthy, got:\n%s", (*seen)[0])
	}

	down = false
	c.add(300 * time.Second)
	tick()
	down = true
	tick()
	tick()
	if *calls != 1 {
		t.Fatalf("streak must reset on recovery, got %d", *calls)
	}
	tick()
	if *calls != 2 {
		t.Fatalf("a second sustained outage should fire, got %d", *calls)
	}
	_ = logs
}
