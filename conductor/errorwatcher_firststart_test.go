package conductor_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

var uvicornBoot = []string{
	"INFO:     Started server process [53543]",
	"INFO:     Waiting for application startup.",
	"INFO:     Application startup complete.",
	"INFO:     Uvicorn running on http://0.0.0.0:31859 (Press CTRL+C to quit)",
}

type firstStart struct {
	t      *testing.T
	w      *conductor.ErrorWatcher
	clock  *triggerClock
	logs   *devserver.LogBuffer
	down   bool
	calls  int
	errLog []string
	said   []string
}

func newFirstStart(t *testing.T, pin string) *firstStart {
	host, logs, _, _ := watcherFixture(t, pin)
	f := &firstStart{t: t, clock: &triggerClock{t: time.Unix(1700000000, 0)}, logs: logs, down: true}
	states := &conductor.StateBoard{}
	f.w = &conductor.ErrorWatcher{
		Host: host, Logs: logs, ID: sbGit.SessionIdentity("conductor", pin),
		Harness: "claude", States: states, Now: f.clock.now,
		Health: func(ctx context.Context) error {
			if f.down {
				return fmt.Errorf("dev server unreachable at http://127.0.0.1:31859: dial tcp 127.0.0.1:31859: connect: connection refused")
			}
			return nil
		},
		Fix: func(ctx context.Context, errLog string, files map[string]string) (string, string, error) {
			f.calls++
			f.errLog = append(f.errLog, errLog)
			f.said = append(f.said, states.Snapshot()[conductor.RoleErrorWatcher].Activity)
			return "fix.txt", "patched\n", nil
		},
	}
	return f
}

func (f *firstStart) cycle(n int) {
	f.t.Helper()
	for i := 0; i < n; i++ {
		f.clock.add(5 * time.Second)
		if err := f.w.Tick(context.Background()); err != nil {
			f.t.Fatalf("tick: %v", err)
		}
	}
}

func TestAHealthTriggeredFixReportsTheHealthErrorNotUnknown(t *testing.T) {
	f := newFirstStart(t, "hlterr")
	f.down = false
	f.cycle(1)
	f.clock.add(3 * time.Minute)
	f.down = true
	f.cycle(4)

	if f.calls != 1 {
		t.Fatalf("a dev server that stopped answering should start one fix agent, got %d", f.calls)
	}
	if strings.Contains(f.said[0], "ERROR: unknown") || !strings.Contains(f.said[0], "connection refused") {
		t.Fatalf("the watcher reported %q; it should say the dev server is not answering and why", f.said[0])
	}
}

func TestASlowFirstStartDoesNotStartAFixAgent(t *testing.T) {
	f := newFirstStart(t, "slowfs")

	f.cycle(6)
	for _, l := range uvicornBoot {
		f.logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, l)
	}
	f.cycle(2)
	f.down = false
	f.cycle(12)

	if f.calls != 0 {
		t.Fatalf("a first start that installs for 30s, then boots and logs uvicorn's startup lines, started %d fix agent(s); first was told:\n%s", f.calls, f.errLog[0])
	}
}

func TestADevServerThatNeverComesUpStillGetsAFixAfterTheFirstStart(t *testing.T) {
	f := newFirstStart(t, "nevrup")

	f.cycle(12)
	if f.calls != 0 {
		t.Fatalf("a dev server still installing a minute in started a fix agent; it was told:\n%s", f.errLog[0])
	}
	f.cycle(48)
	if f.calls == 0 {
		t.Fatal("a dev server that never answered in five minutes got no fix agent")
	}
	if !strings.Contains(f.said[0], "connection refused") {
		t.Fatalf("the watcher reported %q; it should say why the dev server is not answering", f.said[0])
	}
}

func TestARealDevLogErrorDuringTheFirstStartStillStartsAFixAgent(t *testing.T) {
	f := newFirstStart(t, "realer")

	f.cycle(2)
	for _, l := range []string{
		"Traceback (most recent call last):",
		`  File "/app/main.py", line 1, in <module>`,
		"    import nope",
		"ModuleNotFoundError: No module named 'nope'",
	} {
		f.logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, l)
	}
	f.cycle(2)

	if f.calls != 1 {
		t.Fatalf("a Traceback in the dev logs should start one fix agent, got %d", f.calls)
	}
	if !strings.Contains(f.errLog[0], "ModuleNotFoundError: No module named 'nope'") {
		t.Fatalf("the fix agent was not given the error:\n%s", f.errLog[0])
	}
	if !strings.Contains(f.said[0], "Traceback") && !strings.Contains(f.said[0], "ModuleNotFoundError") {
		t.Fatalf("the watcher reported %q, not the error from the logs", f.said[0])
	}
}

func TestRuntimeErrorsWithoutTheClassicSignalsStillStartAFixAgent(t *testing.T) {
	for _, line := range []string{
		"TypeError: Cannot read properties of undefined (reading 'map')",
		" ⨯ app/page.tsx (12:3) @ Home",
		"Exception in thread \"main\" java.lang.NullPointerException",
		"npm ERR! code ELIFECYCLE",
		"error[E0425]: cannot find value `x` in this scope",
	} {
		t.Run(strings.Fields(line)[0], func(t *testing.T) {
			f := newFirstStart(t, "rterr1")
			f.down = false
			f.cycle(1)
			f.logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, line)
			f.cycle(2)
			if f.calls != 1 {
				t.Fatalf("%q in the dev logs started %d fix agents, want 1", line, f.calls)
			}
			if strings.Contains(f.said[0], "ERROR: unknown") {
				t.Fatalf("the watcher reported %q for %q", f.said[0], line)
			}
		})
	}
}
