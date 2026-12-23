package conductor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/projectfs"
	"github.com/nwylynko/clubhouse-cli/runfile"
	"github.com/nwylynko/clubhouse-cli/session"
)

var agentTimeout = 5 * time.Minute

const (
	summaryFile = ".club-summary.txt"

	maxSummaryBytes = 4 << 10

	oneFileConflictsUseText = false
)

var (
	errAgentUnavailable = errors.New("the agent's sandbox did not start")
	errAgentTimedOut    = errors.New("the agent ran out of time")
)

type JobAgent func(ctx context.Context, dir, prompt string, onActivity func(string)) error

var jobNotes = &noteSet{}

type sandboxCheck struct {
	done chan struct{}
	why  string
}

var sandboxChecks = struct {
	sync.Mutex
	running map[string]*sandboxCheck
}{running: map[string]*sandboxCheck{}}

func startSandboxCheck(ctx context.Context, c *harness.Client) *sandboxCheck {
	key := string(c.Name) + "\x00" + c.Bin
	sandboxChecks.Lock()
	defer sandboxChecks.Unlock()
	if check := sandboxChecks.running[key]; check != nil {
		return check
	}
	check := &sandboxCheck{done: make(chan struct{})}
	sandboxChecks.running[key] = check
	go func() {
		defer close(check.done)
		check.why = c.SandboxProblem(context.WithoutCancel(ctx), os.TempDir())
		if check.why == "" {
			if jobNotes.first(string(c.Name)) {
				fleetLog.Infof("the merge and fix agents work in a checkout with %s's tools, inside its own sandbox", c.Name)
			}
			return
		}
		sandboxChecks.Lock()
		delete(sandboxChecks.running, key)
		sandboxChecks.Unlock()
		if jobNotes.first(string(c.Name) + check.why) {
			fleetLog.Warnf("the merge and fix agents work text-only, without tools, because %s's own sandbox can't start here: %s", c.Name, check.why)
		}
	}()
	return check
}

func HarnessJobAgent(ctx context.Context, c *harness.Client) JobAgent {
	if c == nil || !slices.Contains(harness.All, c.Name) {
		return nil
	}
	cp := *c
	cp.DenyRead = append(slices.Clone(cp.DenyRead), session.Home())
	check := startSandboxCheck(ctx, &cp)
	return func(ctx context.Context, dir, prompt string, onActivity func(string)) error {
		select {
		case <-check.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if check.why != "" {
			return &harness.NoSandboxError{Harness: cp.Name, Why: check.why}
		}
		run := cp
		if onActivity != nil {
			run.OnEvent = func(e harness.Event) {
				if a := e.Activity(); a != "" {
					onActivity(a)
				}
			}
		}
		return run.SandboxedAgent(ctx, dir, prompt, &logWriter{log: fleetLog})
	}
}

func runJobAgent(ctx context.Context, agent JobAgent, dir, prompt string, onActivity func(string)) (summary string, err error) {
	actx, cancel := context.WithTimeout(ctx, agentTimeout)
	defer cancel()
	err = agent(actx, dir, prompt, onActivity)
	summary = readSummary(dir)
	switch {
	case errors.Is(err, harness.ErrNoSandbox):
		return "", fmt.Errorf("%w: %v", errAgentUnavailable, err)
	case actx.Err() != nil && ctx.Err() == nil:
		return "", fmt.Errorf("%w: it did not finish within %s", errAgentTimedOut, agentTimeout)
	case err != nil:
		return "", refused("%v", err)
	}
	return summary, nil
}

func readSummary(dir string) string {
	path := filepath.Join(dir, summaryFile)
	defer os.RemoveAll(path) //nolint:errcheck // a summary left behind is only one more changed file
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxSummaryBytes {
		return ""
	}
	data, err := projectfs.ReadFile(dir, summaryFile)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(string(data)), "\n", 2)[0])
	if len(line) > 200 {
		line = line[:200]
	}
	return line
}

func checkHint(dir string) string {
	install := "the project's usual install command"
	if cmd := runfile.Read(dir).Install; len(cmd) > 0 {
		install = "`" + strings.Join(cmd, " ") + "`"
	}
	return "To run a check, install dependencies first with " + install +
		" (the package cache is shared, so it is usually quick), then run the project's own typecheck, lint, build or tests: whatever its package.json scripts, Makefile or equivalent offer that finishes on its own."
}

func timeLimit(what string) string {
	return fmt.Sprintf("You have %g minutes in total, then club stops you and throws the work away. Finish %s first; only then install dependencies or run checks, and only if there is time left.", agentTimeout.Minutes(), what)
}

const jobRules = `Rules:
- Work in the current directory. It holds the project's files but no .git: club does all the git work, so don't run git.
- Don't create, edit or delete anything under .club/.
- Don't start a dev server or anything else that keeps running.
- Start by reading AGENTS.md or README.md if the project has them.
- When you're done, write ONE line saying what you did to ` + summaryFile + ` in the current directory, then exit.`

func conflictPrompt(branch, intent string, conflicted []string, history, checks string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are club's merger, one of the agents that keep several people's AI agents' work merged into one runnable project.\n\n")
	fmt.Fprintf(&b, "Branch %s has been merged into main in this directory, and these files have merge conflicts: %s.\n", branch, strings.Join(conflicted, ", "))
	fmt.Fprintf(&b, "The intent note from the branch's agent: %s\n\n", orNone(intent))
	fmt.Fprintf(&b, "Each conflict is marked with <<<<<<< (main's side), ||||||| (what both started from), ======= and >>>>>>> (the branch's side).\n")
	b.WriteString("Resolve every conflict so both sides' intent survives, favouring the incoming branch when they truly clash. Leave no conflict markers. You may read any file, and change other files when the resolution needs it (an import, a caller), but keep that to what the merge needs.\n")
	if len(conflicted) == 1 {
		b.WriteString("This is a conflict in one file: resolve it and finish. Don't install anything or run checks unless the resolution changed how other code calls this file.\n")
	} else {
		b.WriteString("The conflict spans several files: once they are resolved, run a project check if there is one. " + checks + "\n")
	}
	b.WriteString("\n" + timeLimit("the resolution") + "\n\n" + jobRules + "\n\nWhat happened on each side since they split (from git):\n" + history)
	return b.String()
}

func fixPrompt(errLog, history, checks string) string {
	var b strings.Builder
	b.WriteString("You are club's error-watcher, one of the agents that keep a shared project runnable while several people's AI agents work on it.\n\n")
	b.WriteString("The project's dev server logged this error:\n\n" + errLog + "\n\n")
	b.WriteString("Find the cause and make the smallest fix, in as many files as it needs. Don't refactor or tidy anything else. " + checks + "\n\n")
	b.WriteString(timeLimit("the fix") + "\n\n" + jobRules + "\n\nThe latest changes on main (from git), newest first; the error is often in one of them:\n" + history)
	return b.String()
}

func (j *job) mergeHistory(ctx context.Context, mainSHA, tip string) string {
	base, err := j.rev(ctx, "HEAD")
	if out, berr := j.git.Output(ctx, "merge-base", mainSHA, tip); berr == nil {
		base = strings.TrimSpace(out)
	} else if err != nil {
		return "(not available)\n"
	}
	var b strings.Builder
	for _, side := range []struct{ name, sha string }{{"main", mainSHA}, {"the branch", tip}} {
		log, _ := j.git.Output(ctx, "log", "--oneline", "--no-decorate", "-20", base+".."+side.sha)
		stat, _ := j.git.Output(ctx, "diff", "--stat=100", base, side.sha)
		fmt.Fprintf(&b, "\n== %s ==\n%s%s", side.name, orNone(log), stat)
	}
	return clip(b.String(), 6000)
}

func (j *job) recentHistory(ctx context.Context) string {
	out, err := j.git.Output(ctx, "log", "-10", "--stat=100", "--format=%n%h %s")
	if err != nil {
		return "(not available)\n"
	}
	return clip(out, 6000)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…\n"
}
