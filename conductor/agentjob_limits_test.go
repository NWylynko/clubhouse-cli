package conductor_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
)

func TestAnAgentThatLeavesAGitFileOrFolderIsRefused(t *testing.T) {
	plants := map[string]func(dir string) error{
		"file": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: elsewhere\n"), 0o644)
		},
		"folder": func(dir string) error { return os.MkdirAll(filepath.Join(dir, ".git"), 0o755) },
		"nested": func(dir string) error { return os.MkdirAll(filepath.Join(dir, "sub", ".git"), 0o755) },
	}
	for name, plant := range plants {
		t.Run(name, func(t *testing.T) {
			pin := "lim001"
			f := newConflictFixture(t, pin)
			client, events := eventRecordingControl(t)
			before := f.mainSHA(t)
			agent := &editingAgent{edit: func(dir string) error {
				return errors.Join(resolveMarkers(dir, "app.txt"), plant(dir))
			}}
			m := jobMerger(f, pin, noText(t))
			m.Control, m.PIN, m.Agent = client, pin, agent.run
			logs := captureRefuseLog(t)
			if err := m.Tick(f.ctx); err != nil {
				t.Fatal(err)
			}
			if f.mainSHA(t) != before || len(events.of(controlplane.EventMergeRefused)) != 1 {
				t.Fatal("main moved or the branch was not refused")
			}
			if !strings.Contains(logs.String(), "it left a .git in the checkout") {
				t.Fatalf("the refusal does not say why:\n%s", logs.String())
			}
		})
	}
}

func TestClubsGitUsesItsOwnGitFolderWhateverIsInTheCheckout(t *testing.T) {
	pin := "lim002"
	f := newConflictFixture(t, pin)
	before, after, err := conductor.JobGitAfterPlanting(f.ctx, f.box, sbGit.SessionIdentity("conductor", pin), func(dir string) error {
		if err := sbGit.Run(f.ctx, dir, "init", "--quiet"); err != nil {
			return err
		}
		other := &sbGit.Cmd{Dir: dir, Env: sbGit.SessionIdentity("other", pin).EnvVars()}
		return other.Run(f.ctx, "commit", "--quiet", "--allow-empty", "-m", "another repo")
	})
	if err != nil {
		t.Fatal(err)
	}
	if before == "" || before != after {
		t.Fatalf("club's git read HEAD %q before and %q after another repo appeared in the checkout", before, after)
	}
}

func TestASummaryThatIsNotASmallOrdinaryFileIsIgnored(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("TEXT-FROM-ELSEWHERE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	summaries := map[string]func(path string) error{
		"link":        func(p string) error { return os.Symlink(outside, p) },
		"inside link": func(p string) error { return os.Symlink("app.txt", p) },
		"fifo":        func(p string) error { return syscall.Mkfifo(p, 0o644) },
		"oversized":   func(p string) error { return os.WriteFile(p, []byte("TOO-BIG "+strings.Repeat("x", 5<<10)), 0o644) },
		"folder": func(p string) error {
			return errors.Join(os.Mkdir(p, 0o755), os.WriteFile(filepath.Join(p, "a"), []byte("x"), 0o644))
		},
	}
	for name, write := range summaries {
		t.Run(name, func(t *testing.T) {
			pin := "lim003"
			f := newConflictFixture(t, pin)
			agent := &editingAgent{edit: func(dir string) error {
				return errors.Join(resolveMarkers(dir, "app.txt"), write(filepath.Join(dir, conductor.SummaryFile)))
			}}
			m := jobMerger(f, pin, noText(t))
			m.Agent = agent.run
			done := make(chan error, 1)
			go func() { done <- m.Tick(f.ctx) }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("the merge is stuck reading the summary")
			}
			if got, _ := readMainFile(t, f, "app.txt"); got != "both sides of app.txt\n" {
				t.Fatalf("the merge did not land: app.txt = %q", got)
			}
			msg, _ := sbGit.Output(f.ctx, f.box.Bare, "log", "-1", "--format=%B", "main")
			for _, bad := range []string{"TEXT-FROM-ELSEWHERE", "both sides", "TOO-BIG", conductor.SummaryFile} {
				if strings.Contains(msg, bad) {
					t.Fatalf("the commit has %q in it:\n%s", bad, msg)
				}
			}
		})
	}
}

func hangingAgent(calls *int) conductor.JobAgent {
	return func(ctx context.Context, dir, _ string, _ func(string)) error {
		*calls++
		_ = resolveMarkers(dir, "app.txt")
		<-ctx.Done()
		return ctx.Err()
	}
}

func TestAnAgentThatRunsOutOfTimeGetsOneFreshTextTryBeforeTheBranchIsRefused(t *testing.T) {
	for _, textWorks := range []bool{true, false} {
		t.Run("text works "+strconv.FormatBool(textWorks), func(t *testing.T) {
			defer conductor.SetAgentTimeout(200 * time.Millisecond)()
			pin := "lim004"
			f := newConflictFixture(t, pin)
			client, events := eventRecordingControl(t)
			before := f.mainSHA(t)
			agentCalls, textCalls := 0, 0
			m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, conflicted []string) (map[string]string, error) {
				textCalls++
				if body, _ := os.ReadFile(filepath.Join(dir, "app.txt")); !strings.Contains(string(body), "<<<<<<<") {
					t.Errorf("the text try did not start from a fresh checkout: %q", body)
				}
				if !textWorks {
					return nil, errors.New("no idea")
				}
				return resolveAll(dir, conflicted), nil
			})
			m.Control, m.PIN, m.Agent = client, pin, hangingAgent(&agentCalls)

			if err := m.Tick(f.ctx); err != nil {
				t.Fatal(err)
			}
			if agentCalls != 1 || textCalls != 0 || f.mainSHA(t) != before || len(events.of(controlplane.EventMergeRefused)) != 0 {
				t.Fatalf("after the timeout: agent %d, text %d, refused %d; want 1, 0, 0 and main unchanged",
					agentCalls, textCalls, len(events.of(controlplane.EventMergeRefused)))
			}
			for i := 0; i < 2; i++ {
				if err := m.Tick(f.ctx); err != nil {
					t.Fatal(err)
				}
			}
			if agentCalls != 1 || textCalls != 1 {
				t.Fatalf("after two more ticks: agent %d, text %d; want 1 and 1", agentCalls, textCalls)
			}
			refused, applied := len(events.of(controlplane.EventMergeRefused)), len(events.of(controlplane.EventMergeApplied))
			if textWorks && (refused != 0 || applied != 1) || !textWorks && (refused != 1 || applied != 0 || f.mainSHA(t) != before) {
				t.Fatalf("refused %d, applied %d", refused, applied)
			}

			if err := f.sc.Run(f.ctx, "pull", "--quiet", "origin", "main"); err != nil {
				t.Fatal(err)
			}
			writeCommitPush(t, f.ctx, f.sc, f.seed, "next.txt", "main\n", "main next", "main")
			writeCommitPush(t, f.ctx, f.ac, f.alice, "next.txt", "alice\n", "alice next", "client/alice")
			if err := m.Tick(f.ctx); err != nil {
				t.Fatal(err)
			}
			if agentCalls != 2 {
				t.Fatalf("a new push went to text mode instead of the agent: agent calls %d", agentCalls)
			}
		})
	}
}

func TestAHealThatRunsOutOfTimeGetsOneFreshTextTry(t *testing.T) {
	for _, textWorks := range []bool{true, false} {
		t.Run("text works "+strconv.FormatBool(textWorks), func(t *testing.T) {
			defer conductor.SetAgentTimeout(200 * time.Millisecond)()
			pin := "lim005"
			f := newConflictFixture(t, pin)
			if err := f.ac.Run(f.ctx, "push", "origin", ":client/alice"); err != nil {
				t.Fatal(err)
			}
			writeCommitPush(t, f.ctx, f.sc, f.seed, "app.txt", "<<<<<<< a\nx\n=======\ny\n>>>>>>> b\n", "markers", "main")
			client, events := eventRecordingControl(t)
			agentCalls, textCalls := 0, 0
			m := jobMerger(f, pin, func(_ context.Context, dir, _, _ string, marked []string) (map[string]string, error) {
				textCalls++
				if !textWorks {
					return nil, errors.New("no idea")
				}
				return resolveAll(dir, marked), nil
			})
			m.Control, m.PIN, m.Agent = client, pin, hangingAgent(&agentCalls)
			if err := m.Tick(f.ctx); err != nil {
				t.Fatal(err)
			}
			if agentCalls != 1 || textCalls != 0 || len(events.of(controlplane.EventMergeRefused)) != 0 {
				t.Fatalf("after the timeout: agent %d, text %d, refused %d", agentCalls, textCalls, len(events.of(controlplane.EventMergeRefused)))
			}
			for i := 0; i < 2; i++ {
				if err := m.Tick(f.ctx); err != nil {
					t.Fatal(err)
				}
			}
			if agentCalls != 1 || textCalls != 1 {
				t.Fatalf("after two more ticks: agent %d, text %d; want 1 and 1", agentCalls, textCalls)
			}
			got, _ := readMainFile(t, f, "app.txt")
			if refused := len(events.of(controlplane.EventMergeRefused)); textWorks != (got == "resolved line\n") || textWorks != (refused == 0) {
				t.Fatalf("app.txt = %q, refused %d", got, refused)
			}
		})
	}
}

func TestThePromptStatesTheTimeLimit(t *testing.T) {
	pin := "lim006"
	f := newConflictFixture(t, pin)
	agent := &editingAgent{edit: func(dir string) error { return resolveMarkers(dir, "app.txt") }}
	m := jobMerger(f, pin, noText(t))
	m.Agent = agent.run
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	prompts := map[string]string{"merge": agent.prompts[0], "fix": conductor.FixPrompt("Error: x", "", "")}
	for name, p := range prompts {
		if !strings.Contains(p, "You have 5 minutes in total") {
			t.Errorf("the %s prompt does not state the limit:\n%s", name, p)
		}
	}
}

func TestATimeoutStopsWhatTheAgentStarted(t *testing.T) {
	defer conductor.SetAgentTimeout(2 * time.Second)()
	w := newFakeWorld(t, "claude")
	t.Setenv("FAKE_SPAWN", "1")
	pin := "lim007"
	f := newConflictFixture(t, pin)
	m := jobMerger(f, pin, noText(t))
	m.Agent = conductor.HarnessJobAgent(f.ctx, &harness.Client{Name: harness.Claude, Bin: w.bin})
	start := time.Now()
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("the tick took %v with a 2s limit", took)
	}
	b, err := os.ReadFile(filepath.Join(w.log, "child"))
	if err != nil {
		t.Fatalf("fixture: the agent never started its child: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) == nil && !zombie(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("the agent's child %d is still running after the timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
	noJobsLeft(t)
}

func zombie(pid int) bool {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	return runtime.GOOS == "linux" && err == nil && strings.Contains(string(b), ") Z ")
}

func TestTheSandboxCheckRunsOnceAndDoesNotHoldUpTheStart(t *testing.T) {
	w := newFakeWorld(t, "claude")
	t.Setenv("FAKE_SLOW_VERSION", "2")
	t.Setenv("FAKE_VERSION", "2.1.300")
	client := &harness.Client{Name: harness.Claude, Bin: w.bin}
	start := time.Now()
	merger, watcher := conductor.HarnessJobAgent(context.Background(), client), conductor.HarnessJobAgent(context.Background(), client)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("HarnessJobAgent waited %v for the sandbox check", took)
	}
	for _, agent := range []conductor.JobAgent{merger, watcher} {
		if err := agent(context.Background(), t.TempDir(), "x", nil); !errors.Is(err, harness.ErrNoSandbox) {
			t.Fatalf("err = %v, want the check's result", err)
		}
	}
	if runs := w.runs(t); len(runs) != 0 {
		t.Fatalf("the agent ran %d time(s) although its sandbox can't start", len(runs))
	}
	if b, _ := os.ReadFile(filepath.Join(w.log, "versions")); strings.Count(string(b), "x") != 1 {
		t.Fatalf("the check ran %d times, want 1", strings.Count(string(b), "x"))
	}
}

func TestALongMainSideDoesNotPushTheBranchOutOfThePrompt(t *testing.T) {
	pin := "lim008"
	f := newConflictFixture(t, pin)
	for i := 0; i < 120; i++ {
		name := "main-side-" + strings.Repeat("x", 60) + strconv.Itoa(i) + ".txt"
		if err := os.WriteFile(filepath.Join(f.seed, name), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.sc.Run(f.ctx, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, f.ctx, f.sc, f.seed, "last.txt", "x\n", "MAIN-SIDE-COMMIT", "main")
	writeCommitPush(t, f.ctx, f.ac, f.alice, "alice-only.txt", "x\n", "BRANCH-SIDE-COMMIT", "client/alice")
	agent := &editingAgent{edit: func(dir string) error { return resolveMarkers(dir, "app.txt") }}
	m := jobMerger(f, pin, noText(t))
	m.Agent = agent.run
	if err := m.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if agent.calls != 1 {
		t.Fatalf("the agent ran %d times, want 1", agent.calls)
	}
	prompt := agent.prompts[0]
	if !strings.Contains(prompt, "…") {
		t.Fatal("fixture: main's side was not long enough to be clipped")
	}
	for _, want := range []string{"MAIN-SIDE-COMMIT", "BRANCH-SIDE-COMMIT", "alice-only.txt"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %s", want)
		}
	}
}
