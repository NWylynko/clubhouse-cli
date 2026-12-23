package conductor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/projectfs"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

var watcherLog = logx.New("watcher")

type Fixer func(ctx context.Context, errLog string, files map[string]string) (path string, content string, err error)

type ErrorWatcher struct {
	Host    *canonical.Host
	Logs    LogSource
	ID      sbGit.Identity
	Fix     Fixer
	Agent   JobAgent
	Harness string
	States  *StateBoard
	Control *controlplane.Client
	PIN     string

	Settle   time.Duration
	MaxWait  time.Duration
	Cooldown time.Duration

	Health          func(ctx context.Context) error
	HealthStreak    int
	FirstStartGrace time.Duration

	Now func() time.Time

	mu           sync.Mutex
	seen         int
	pending      string
	firstPending time.Time
	lastAppend   time.Time
	lastFix      time.Time
	fixed        map[string]bool
	unhealthy    int
	healthErr    string
	healthFixed  bool
	watching     time.Time
	Fixes        int
}

const (
	defaultSettle       = 5 * time.Second
	defaultMaxWait      = 30 * time.Second
	defaultCooldown     = 60 * time.Second
	defaultHealthStreak = 3
	defaultFirstStart   = 3 * time.Minute
)

func (e *ErrorWatcher) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *ErrorWatcher) settle() time.Duration {
	if e.Settle > 0 {
		return e.Settle
	}
	return defaultSettle
}

func (e *ErrorWatcher) maxWait() time.Duration {
	if e.MaxWait > 0 {
		return e.MaxWait
	}
	return defaultMaxWait
}

func (e *ErrorWatcher) cooldown() time.Duration {
	if e.Cooldown > 0 {
		return e.Cooldown
	}
	return defaultCooldown
}

func (e *ErrorWatcher) healthStreak() int {
	if e.HealthStreak > 0 {
		return e.HealthStreak
	}
	return defaultHealthStreak
}

func (e *ErrorWatcher) firstStartGrace() time.Duration {
	if e.FirstStartGrace > 0 {
		return e.FirstStartGrace
	}
	return defaultFirstStart
}

func (e *ErrorWatcher) harnessName() string {
	if e.Harness == "" {
		return "harness"
	}
	return e.Harness
}

func (e *ErrorWatcher) Name() string { return "error-watcher" }

func (e *ErrorWatcher) Tick(ctx context.Context) error {
	if e.Logs == nil || e.Host == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()

	if e.watching.IsZero() {
		e.watching = now
	}
	e.pollLogs(now)
	e.pollHealth(ctx, now)

	chunk, fromHealth := e.due(now)
	if chunk == "" {
		return nil
	}
	if !e.lastFix.IsZero() && now.Sub(e.lastFix) < e.cooldown() {
		return nil
	}
	fp := fingerprint(chunk)
	if !fromHealth && e.fixed[fp] {
		e.pending = ""
		return nil
	}
	errLine := firstErrorLine(chunk)
	if fromHealth {
		errLine = "dev server not answering: " + e.healthErr
	}
	if e.Control != nil && e.PIN != "" {
		msg := errLine
		e.Control.PutConvergenceBestEffort(ctx, e.PIN, controlplane.Convergence{
			LastError: &msg, Watcher: "fixing",
		})
	}

	j, err := newJob(ctx, e.Host, e.ID, watcherLog)
	if err != nil {
		return err
	}
	defer j.Close()
	main, err := j.fetchMain(ctx)
	if err != nil {
		return err
	}
	if err := j.checkout(ctx, main); err != nil {
		return err
	}

	writePath := "clubhouse-fix.log"
	writeBody := fmt.Sprintf("auto-fix for log error:\n%s\n", errLine)
	commitMsg := "error-watcher: auto-fix"
	var expected []string
	if e.Agent != nil {
		watcherLog.Infof("dev-server error detected — %s looking for a fix: %s", e.harnessName(), errLine)
		e.States.Working(RoleErrorWatcher, e.harnessName()+" fixing: "+errLine)
		defer e.States.Idle(RoleErrorWatcher)
		summary, aerr := runJobAgent(ctx, e.Agent, j.Dir, fixPrompt(chunk, j.recentHistory(ctx), checkHint(j.Dir)), func(a string) {
			e.States.Working(RoleErrorWatcher, fmt.Sprintf("%s: %s", e.harnessName(), oneLine(a)))
		})
		if errors.Is(aerr, errAgentUnavailable) {
			e.Agent = nil
			watcherLog.Warnf("%v — fixes use text-only mode from now on", aerr)
			return nil
		}
		if aerr != nil {
			e.bank(now, fp, fromHealth)
			watcherLog.Warnf("%s could not produce a fix: %v", e.harnessName(), aerr)
			return nil
		}
		writePath = ""
		commitMsg = "error-watcher: fix"
		if summary != "" {
			commitMsg = "error-watcher: " + summary
		}
	} else if e.Fix != nil {
		watcherLog.Infof("dev-server error detected — %s generating a fix: %s", e.harnessName(), errLine)
		e.States.Working(RoleErrorWatcher, e.harnessName()+" fixing: "+errLine)
		defer e.States.Idle(RoleErrorWatcher)
		p, body, ferr := e.Fix(ctx, chunk, readTree(j.Dir))
		if ferr != nil {
			e.bank(now, fp, fromHealth)
			watcherLog.Warnf("%s could not produce a fix: %v", e.harnessName(), ferr)
			return ferr
		}
		writePath, writeBody = p, body
		commitMsg = "error-watcher: fix " + p
	} else {
		watcherLog.Infof("dev-server error detected — no harness, writing marker file: %s", errLine)
	}

	if writePath != "" {
		if err := projectfs.WriteFile(j.Dir, writePath, []byte(writeBody)); err != nil {
			e.bank(now, fp, fromHealth)
			watcherLog.Warnf("%s's fix was not applied: %v", e.harnessName(), err)
			return err
		}
		expected = []string{writePath}
	}
	if _, err := j.stage(ctx, expected); err != nil {
		e.bank(now, fp, fromHealth)
		watcherLog.Warnf("%s's fix was not applied: %v", e.harnessName(), err)
		return nil
	}
	if err := syncengine.GuardStagedWith(ctx, j.git); err != nil {
		e.bank(now, fp, fromHealth)
		watcherLog.Warnf("%s's fix was not applied: %v", e.harnessName(), err)
		return nil
	}
	if !j.changed(ctx) {
		watcherLog.Infof("%s produced no change — nothing to push", e.harnessName())
		e.bank(now, fp, fromHealth)
		return nil
	}
	if e.Fix != nil || e.Agent != nil {
		watcherLog.Infof("%s wrote a fix — pushing to main: %s", e.harnessName(), commitMsg)
	}
	if err := j.commitAndPush(ctx, commitMsg); err != nil {
		if errors.Is(err, errMainMoved) {
			e.lastFix, e.pending = now, ""
			watcherLog.Infof("main moved while the fix was being made and it no longer applies cleanly — the error is looked at again if it comes back")
			return nil
		}
		return err
	}
	e.bank(now, fp, fromHealth)
	e.Fixes++
	if e.Control != nil && e.PIN != "" {
		cleared := ""
		e.Control.PutConvergenceBestEffort(ctx, e.PIN, controlplane.Convergence{
			LastError: &cleared, Watcher: "idle",
		})
	}
	return nil
}

func (e *ErrorWatcher) pollLogs(now time.Time) {
	all := e.Logs.Watchable()
	if len(all) < e.seen {
		e.seen = 0
	}
	if len(all) <= e.seen {
		return
	}
	chunk := all[e.seen:]
	e.seen = len(all)
	if strings.TrimSpace(chunk) == "" {
		return
	}
	if e.pending == "" {
		e.firstPending = now
	}
	e.pending += chunk
	e.lastAppend = now
}

func (e *ErrorWatcher) pollHealth(ctx context.Context, now time.Time) {
	if e.Health == nil {
		return
	}
	err := e.Health(ctx)
	if errors.Is(err, ErrHealthUnknown) {
		return
	}
	if err != nil {
		e.healthErr = err.Error()
		if now.Sub(e.watching) < e.firstStartGrace() {
			return
		}
		e.unhealthy++
		return
	}
	e.unhealthy, e.healthErr, e.healthFixed = 0, "", false
}

func (e *ErrorWatcher) due(now time.Time) (string, bool) {
	if e.pending != "" {
		quiet := now.Sub(e.lastAppend) >= e.settle()
		waited := now.Sub(e.firstPending) >= e.maxWait()
		if quiet || waited {
			if looksLikeError(e.pending) {
				return e.pending, false
			}
			e.pending = ""
		}
	}
	if e.unhealthy >= e.healthStreak() && !e.healthFixed {
		return fmt.Sprintf("the dev server is not answering: %s\n\nlast output:\n%s",
			e.healthErr, e.pending), true
	}
	return "", false
}

func (e *ErrorWatcher) bank(now time.Time, fp string, fromHealth bool) {
	e.lastFix = now
	e.pending = ""
	if fromHealth {
		e.healthFixed = true
		e.unhealthy = 0
		return
	}
	if e.fixed == nil {
		e.fixed = map[string]bool{}
	}
	e.fixed[fp] = true
}

func fingerprint(s string) string {
	line := firstErrorLine(s)
	if line == "" || line == "ERROR: unknown" {
		for _, l := range strings.Split(s, "\n") {
			if strings.TrimSpace(l) != "" {
				line = strings.TrimSpace(l)
				break
			}
		}
	}
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(line) {
		switch {
		case r >= '0' && r <= '9':
		case r == ' ' || r == '\t':
			space = b.Len() > 0
		default:
			if space {
				b.WriteByte(' ')
				space = false
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func readTree(root string) map[string]string {
	out := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 64*1024 {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		data, err := projectfs.ReadFile(root, rel)
		if err != nil || !utf8Text(data) {
			return nil
		}
		out[rel] = string(data)
		return nil
	})
	return out
}

func utf8Text(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return false
		}
	}
	return true
}

var errorSignals = []string{
	"ERROR:",
	"Failed to compile",
	"Module not found",
	"SyntaxError",
	"Unexpected token",
	"Cannot find module",
	"error TS",
	"panic:",
	"Traceback (",
	"Error:",
	"Exception",
	"FATAL",
	"npm ERR!",
	"error[E",
	"⨯",
}

func looksLikeError(s string) bool {
	for _, sig := range errorSignals {
		if strings.Contains(s, sig) {
			return true
		}
	}
	return false
}

func firstErrorLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		for _, sig := range errorSignals {
			if strings.Contains(line, sig) {
				return strings.TrimSpace(line)
			}
		}
	}
	return "ERROR: unknown"
}
