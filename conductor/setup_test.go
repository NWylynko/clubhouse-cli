package conductor_test

import (
	"context"
	"errors"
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

type clock struct{ now time.Time }

func (c *clock) Now() time.Time          { return c.now }
func (c *clock) Advance(d time.Duration) { c.now = c.now.Add(d) }

type logBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func captureLog(t *testing.T) *logBuf {
	t.Helper()
	buf := &logBuf{}
	prev := logx.SetOutput(buf)
	t.Cleanup(func() { logx.SetOutput(prev) })
	return buf
}

func briefedHost(t *testing.T) *canonical.Host {
	t.Helper()
	ctx := context.Background()
	h, err := canonical.Create(ctx, t.TempDir(), "bkoff1")
	if err != nil {
		t.Fatal(err)
	}
	if err := conductor.WriteBrief(ctx, h, sbGit.SessionIdentity("test", "bkoff1"), "a todo app"); err != nil {
		t.Fatal(err)
	}
	return h
}

const tick = 2 * time.Second

func TestAFailingSetupAgentBacksOffInsteadOfRetryingEveryTick(t *testing.T) {
	captureLog(t)
	clk := &clock{now: time.Unix(1_800_000_000, 0)}
	var runs int
	s := &conductor.Setup{
		Host: briefedHost(t), ID: sbGit.SessionIdentity("conductor", "bkoff1"), Harness: "claude",
		Agent: func(context.Context, string, string, func(string)) error {
			runs++
			return errors.New("harness claude: exit status 1")
		},
		Now: clk.Now,
	}
	ctx := context.Background()

	for range 15 {
		_ = s.Tick(ctx)
		clk.Advance(tick)
	}
	if runs > 3 {
		t.Fatalf("the agent ran %d times in 30s of 2s ticks — it should back off, not spin", runs)
	}
	if runs == 0 {
		t.Fatal("the agent never ran")
	}

	before := runs
	clk.Advance(10 * time.Minute)
	_ = s.Tick(ctx)
	if runs != before+1 {
		t.Fatalf("after a long wait the agent ran %d more times, want exactly 1 retry", runs-before)
	}
}

func TestASetupAgentThatIsNotLoggedInWarnsPlainlyAndWaitsForTheLogin(t *testing.T) {
	logs := captureLog(t)
	clk := &clock{now: time.Unix(1_800_000_000, 0)}
	var runs, checks int
	loggedIn := false
	s := &conductor.Setup{
		Host: briefedHost(t), ID: sbGit.SessionIdentity("conductor", "bkoff1"), Harness: "claude",
		Agent: func(context.Context, string, string, func(string)) error {
			runs++
			if !loggedIn {
				return &harness.LoginError{Harness: harness.Claude, Err: errors.New("harness claude: exit status 1")}
			}
			return errors.New("stop here")
		},
		Login: func(context.Context) harness.Login {
			checks++
			if loggedIn {
				return harness.Login{Harness: harness.Claude, State: harness.LoggedIn}
			}
			return harness.Login{Harness: harness.Claude, State: harness.LoggedOut}
		},
		Now: clk.Now,
	}
	ctx := context.Background()

	for range 30 {
		_ = s.Tick(ctx)
		clk.Advance(tick)
	}
	if runs != 1 {
		t.Fatalf("the agent ran %d times while claude was logged out — after the first failure only the cheap login check may run", runs)
	}
	out := logs.String()
	if n := strings.Count(out, "not logged in"); n != 1 {
		t.Fatalf("the not-logged-in WARN appeared %d times, want once:\n%s", n, out)
	}
	if !strings.Contains(out, "WARN") || !strings.Contains(out, "/login") {
		t.Fatalf("the WARN does not point at the fix:\n%s", out)
	}
	if checks == 0 || checks > 5 {
		t.Fatalf("the login check ran %d times in 60s — want a slow recheck, not one per tick", checks)
	}

	loggedIn = true
	clk.Advance(time.Minute)
	err := s.Tick(ctx)
	if runs != 2 {
		t.Fatalf("once claude is logged in again the agent should run; runs = %d, tick returned %v", runs, err)
	}
	if !strings.Contains(logs.String(), "resuming") {
		t.Fatalf("no line says setup is resuming:\n%s", logs.String())
	}
}
