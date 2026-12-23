package conductor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/durability"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

var mergerLog = logx.New("merger")

type Role interface {
	Name() string
	Tick(ctx context.Context) error
}

type Fleet struct {
	Roles    []Role
	Detached []Role
	After    []Role

	mu       sync.Mutex
	inFlight map[string]bool
}

var fleetLog = logx.New("fleet")

func (f *Fleet) TickRoles(ctx context.Context) error {
	f.startDetached(ctx)
	return f.runRoles(ctx, f.Roles)
}

func (f *Fleet) TickRolesToCompletion(ctx context.Context) error {
	all := make([]Role, 0, len(f.Roles)+len(f.Detached))
	all = append(all, f.Roles...)
	for _, r := range f.Detached {
		if f.claim(r.Name()) {
			defer f.release(r.Name())
			all = append(all, r)
		}
	}
	return f.runRoles(ctx, all)
}

func (f *Fleet) startDetached(ctx context.Context) {
	for _, r := range f.Detached {
		if !f.claim(r.Name()) {
			fleetLog.Debugf("%s is still running from an earlier tick — not starting it again", r.Name())
			continue
		}
		go func(r Role) {
			defer f.release(r.Name())
			if err := r.Tick(ctx); err != nil {
				fleetLog.Warnf("%s: %v", r.Name(), err)
			}
		}(r)
	}
}

func (f *Fleet) runRoles(ctx context.Context, roles []Role) error {
	var wg sync.WaitGroup
	errCh := make(chan error, len(roles))
	for _, r := range roles {
		wg.Add(1)
		go func(r Role) {
			defer wg.Done()
			if err := r.Tick(ctx); err != nil {
				errCh <- fmt.Errorf("%s: %w", r.Name(), err)
			}
		}(r)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		return err
	}
	return nil
}

func (f *Fleet) claim(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inFlight[name] {
		return false
	}
	if f.inFlight == nil {
		f.inFlight = map[string]bool{}
	}
	f.inFlight[name] = true
	return true
}

func (f *Fleet) release(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.inFlight, name)
}

func (f *Fleet) TickAfter(ctx context.Context) error {
	for _, r := range f.After {
		if err := r.Tick(ctx); err != nil {
			return fmt.Errorf("%s: %w", r.Name(), err)
		}
	}
	return nil
}

func (f *Fleet) TickAll(ctx context.Context) error {
	if err := f.TickRolesToCompletion(ctx); err != nil {
		return err
	}
	return f.TickAfter(ctx)
}

type ConflictResolver func(ctx context.Context, workDir, branch, intent string, conflicted []string) (map[string]string, error)

type Merger struct {
	Host         *canonical.Host
	ID           sbGit.Identity
	Resolve      ConflictResolver
	Agent        JobAgent
	Harness      string
	Mirror       *durability.Mirror
	HarnessCalls atomic.Int64
	Control      *controlplane.Client
	PIN          string
	States       *StateBoard

	refusedMu   sync.Mutex
	refused     map[string]string
	markersSeen string
	demoHeld    map[string]string
	textNext    map[string]string
}

func (m *Merger) agentFor(branch, sha string, files []string) JobAgent {
	if m.textNext[branch] == sha || (oneFileConflictsUseText && len(files) == 1) {
		return nil
	}
	return m.Agent
}

func (m *Merger) useTextNext(branch, sha string) {
	if m.textNext == nil {
		m.textNext = map[string]string{}
	}
	m.textNext[branch] = sha
}

func (m *Merger) harnessName() string {
	if m.Harness == "" {
		return "harness"
	}
	return m.Harness
}

func (m *Merger) Name() string { return "merger" }

func (m *Merger) Tick(ctx context.Context) error {
	ahead, err := m.Host.BranchesAheadOfMain(ctx)
	if err != nil {
		return err
	}
	ahead = m.holdForDemo(ctx, ahead)
	if branch, ok := m.nextToMerge(ctx, ahead); ok {
		m.States.Working(RoleMerger, "merging "+branch)
		err := m.mergeBranch(ctx, branch)
		m.States.Idle(RoleMerger)
		if err != nil {
			return err
		}
	}
	if err := m.sweepMainMarkers(ctx); err != nil {
		return err
	}
	m.publishConvergence(ctx)
	return nil
}

func (m *Merger) mergeBranch(ctx context.Context, branch string) error {
	c := &sbGit.Cmd{Dir: m.Host.Work, Env: m.ID.EnvVars()}
	if err := c.Run(ctx, "fetch", "origin"); err != nil {
		return err
	}
	if err := c.Run(ctx, "checkout", "main"); err != nil {
		return err
	}
	if err := c.Run(ctx, "reset", "--hard", "origin/main"); err != nil {
		return err
	}

	if c.Run(ctx, "merge-base", "--is-ancestor", "origin/"+branch, "HEAD") == nil {
		mergerLog.Debugf("%s is already in main; the local copy of the session's git has not caught up yet", branch)
		return nil
	}

	intent := m.readIntent(ctx, branch)
	err := c.Run(ctx, "merge", "--no-edit", "origin/"+branch)
	if err == nil {
		if err := c.Run(ctx, "push", "origin", "main"); err != nil {
			return err
		}
		mergerLog.Infof("merged %s into main (clean, no AI needed)", branch)
		head, _ := c.Output(ctx, "rev-parse", "HEAD")
		m.publishApplied(ctx, branch, intent, strings.TrimSpace(head), 0)
		m.afterMainAdvanced()
		return nil
	}

	conflicted := listConflicted(ctx, m.Host.Work)
	mainSHA, _ := c.Output(ctx, "rev-parse", "HEAD")
	tip, _ := c.Output(ctx, "rev-parse", "origin/"+branch)
	if err := abortMergeErr(ctx, c); err != nil {
		return err
	}
	if m.Resolve == nil {
		m.refuse(ctx, branch, controlplane.RefusedNoAgent, conflicted)
		return nil
	}
	mergerLog.Infof("conflict merging %s — %s resolving %d file(s): %s",
		branch, m.harnessName(), len(conflicted), strings.Join(conflicted, ", "))
	m.States.Working(RoleMerger, fmt.Sprintf("%s resolving %d conflict(s) on %s",
		m.harnessName(), len(conflicted), branch))
	tip = strings.TrimSpace(tip)
	pushed, err := m.resolveInJob(ctx, branch, intent, strings.TrimSpace(mainSHA), tip)
	var why *refusal
	switch {
	case errors.Is(err, errMainMoved):
		mergerLog.Infof("main moved while %s was being resolved and the result no longer merges cleanly — trying again on the next tick", branch)
		return nil
	case errors.Is(err, errAgentUnavailable):
		m.Agent = nil
		mergerLog.Warnf("%v — merges use text-only mode from now on; trying %s again on the next tick", err, branch)
		return nil
	case errors.Is(err, errAgentTimedOut):
		m.useTextNext(branch, tip)
		mergerLog.Warnf("%v — trying %s once more on the next tick, in text-only mode", err, branch)
		return nil
	case errors.As(err, &why):
		delete(m.textNext, branch)
		mergerLog.Warnf("%s could not resolve %s: %v", m.harnessName(), branch, err)
		m.refuse(ctx, branch, controlplane.RefusedAgentFailed, conflicted)
		return nil
	case err != nil:
		return err
	}
	delete(m.textNext, branch)
	m.publishApplied(ctx, branch, intent, pushed, len(conflicted))
	m.afterMainAdvanced()
	return nil
}

func (m *Merger) resolveInJob(ctx context.Context, branch, intent, mainSHA, tip string) (string, error) {
	j, err := newJob(ctx, m.Host, m.ID, mergerLog)
	if err != nil {
		return "", err
	}
	defer j.Close()
	if err := j.checkout(ctx, mainSHA); err != nil {
		return "", err
	}
	if j.git.Run(ctx, "-c", "merge.conflictStyle=zdiff3", "merge", "--no-commit", tip) == nil {
		return "", fmt.Errorf("%s merged cleanly in a fresh checkout but not in the conductor's own", branch)
	}
	conflicted := j.conflicted(ctx)
	m.HarnessCalls.Add(1)
	var summary string
	if agent := m.agentFor(branch, tip, conflicted); agent != nil {
		prompt := conflictPrompt(branch, intent, conflicted, j.mergeHistory(ctx, mainSHA, tip), checkHint(j.Dir))
		summary, err = runJobAgent(ctx, agent, j.Dir, prompt, func(a string) {
			m.States.Working(RoleMerger, fmt.Sprintf("%s: %s", m.harnessName(), oneLine(a)))
		})
		if err != nil {
			return "", err
		}
	} else {
		files, rerr := m.Resolve(ctx, j.Dir, branch, intent, conflicted)
		if rerr != nil {
			return "", refused("%v", rerr)
		}
		if err := writeAll(j.Dir, files); err != nil {
			return "", err
		}
	}
	extra, err := j.stage(ctx, conflicted)
	if err != nil {
		return "", err
	}
	mergerLog.Infof("%s resolved %d file(s) on %s — committing to main", m.harnessName(), len(conflicted), branch)
	msg := fmt.Sprintf("merge %s into main", branch)
	if summary != "" {
		msg += "\n\n" + summary
	}
	if len(extra) > 0 {
		msg += "\n\nAlso changed: " + strings.Join(extra, ", ")
		mergerLog.Infof("%s also changed %s", m.harnessName(), strings.Join(extra, ", "))
	}
	if intent != "" {
		msg += "\n\nClub-Intent: " + intent
	}
	if err := j.commitAndPush(ctx, msg); err != nil {
		return "", err
	}
	return j.rev(ctx, "HEAD")
}

func writeAll(dir string, files map[string]string) error {
	for path, body := range files {
		if err := writeFile(dir, path, body); err != nil {
			return err
		}
	}
	return nil
}

func abortMergeErr(ctx context.Context, c *sbGit.Cmd) error {
	if err := c.Run(ctx, "merge", "--abort"); err != nil {
		return fmt.Errorf("abort the merge: %w", err)
	}
	return nil
}

func abortMerge(ctx context.Context, c *sbGit.Cmd, branch string) {
	if err := abortMergeErr(ctx, c); err != nil {
		mergerLog.Warnf("merging %s: %v", branch, err)
	}
}

func (m *Merger) sweepMainMarkers(ctx context.Context) error {
	c := &sbGit.Cmd{Dir: m.Host.Work, Env: m.ID.EnvVars()}
	if err := c.Run(ctx, "fetch", "origin"); err != nil {
		return err
	}
	if err := c.Run(ctx, "checkout", "main"); err != nil {
		return err
	}
	if err := c.Run(ctx, "reset", "--hard", "origin/main"); err != nil {
		return err
	}
	marked := conflictMarkerFiles(ctx, m.Host.Work)
	if len(marked) == 0 {
		return nil
	}
	mainSHA := m.tipOf(ctx, "main")
	if m.markersReported(mainSHA) {
		return nil
	}

	if m.Resolve == nil {
		m.reportMarkers(ctx, marked)
		return nil
	}
	mergerLog.Infof("main carries leftover conflict markers in %d file(s): %s — %s healing",
		len(marked), strings.Join(marked, ", "), m.harnessName())
	m.States.Working(RoleMerger, fmt.Sprintf("%s healing conflict markers on main (%d file(s))",
		m.harnessName(), len(marked)))
	defer m.States.Idle(RoleMerger)
	head, err := c.Output(ctx, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	head = strings.TrimSpace(head)
	err = m.healInJob(ctx, head, marked)
	var why *refusal
	switch {
	case errors.Is(err, errMainMoved):
		return nil
	case errors.Is(err, errAgentUnavailable):
		m.Agent = nil
		mergerLog.Warnf("%v — merges use text-only mode from now on", err)
		return nil
	case errors.Is(err, errAgentTimedOut):
		m.useTextNext("main", head)
		mergerLog.Warnf("%v — trying the markers on main once more on the next tick, in text-only mode", err)
		return nil
	case errors.As(err, &why):
		delete(m.textNext, "main")
		mergerLog.Warnf("%s could not heal markers: %v", m.harnessName(), err)
		m.reportMarkers(ctx, marked)
		return nil
	case err != nil:
		return err
	}
	delete(m.textNext, "main")
	mergerLog.Infof("healed conflict markers on main (%d file(s))", len(marked))
	m.afterMainAdvanced()
	return nil
}

func (m *Merger) healInJob(ctx context.Context, mainSHA string, marked []string) error {
	j, err := newJob(ctx, m.Host, m.ID, mergerLog)
	if err != nil {
		return err
	}
	defer j.Close()
	if err := j.checkout(ctx, mainSHA); err != nil {
		return err
	}
	m.HarnessCalls.Add(1)
	if agent := m.agentFor("main", mainSHA, marked); agent != nil {
		prompt := conflictPrompt("main", "(none: these markers were committed to main by mistake)", marked, j.recentHistory(ctx), checkHint(j.Dir))
		if _, err := runJobAgent(ctx, agent, j.Dir, prompt, func(a string) {
			m.States.Working(RoleMerger, fmt.Sprintf("%s: %s", m.harnessName(), oneLine(a)))
		}); err != nil {
			return err
		}
	} else {
		files, rerr := m.Resolve(ctx, j.Dir, "main (committed conflict markers)", "", marked)
		if rerr != nil {
			return refused("%v", rerr)
		}
		if err := writeAll(j.Dir, files); err != nil {
			return err
		}
	}
	if _, err := j.stage(ctx, marked); err != nil {
		return err
	}
	return j.commitAndPush(ctx, "conductor: heal leftover conflict markers on main")
}

func (m *Merger) demoOn(ctx context.Context) bool {
	if m.Control == nil || m.PIN == "" {
		return false
	}
	sess, ok := m.Control.Cached(m.PIN)
	if !ok {
		var err error
		if sess, err = m.Control.Session(ctx, m.PIN); err != nil {
			return false
		}
	}
	return sess.Demo != nil
}

func (m *Merger) holdForDemo(ctx context.Context, ahead []string) []string {
	if !m.demoOn(ctx) {
		m.demoHeld = nil
		return ahead
	}
	if m.demoHeld == nil {
		m.demoHeld = map[string]string{}
	}
	var acked []string
	for _, branch := range ahead {
		tip := m.tipOf(ctx, branch)
		ack, _ := sbGit.Output(ctx, m.Host.Bare, "rev-parse", "--verify", "-q", controlplane.DemoAckRefPrefix+branch)
		if tip != "" && strings.TrimSpace(ack) == tip {
			acked = append(acked, branch)
			continue
		}
		if m.demoHeld[branch] == tip {
			continue
		}
		m.demoHeld[branch] = tip
		mergerLog.Infof("holding %s: the session is in demo mode and it was not synced with --during-demo", branch)
		m.publishRefused(ctx, controlplane.MergeRefusal{Branch: branch, SHA: tip, Reason: controlplane.RefusedDemoMode})
	}
	return acked
}

func (m *Merger) tipOf(ctx context.Context, branch string) string {
	out, err := sbGit.Output(ctx, m.Host.Bare, "rev-parse", "refs/heads/"+branch)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (m *Merger) nextToMerge(ctx context.Context, ahead []string) (string, bool) {
	m.refusedMu.Lock()
	defer m.refusedMu.Unlock()
	for _, branch := range ahead {
		at, wasRefused := m.refused[branch]
		if !wasRefused {
			return branch, true
		}
		if tip := m.tipOf(ctx, branch); tip != at {
			delete(m.refused, branch)
			return branch, true
		}
	}
	return "", false
}

func (m *Merger) refuse(ctx context.Context, branch string, reason controlplane.MergeRefusedReason, conflicted []string) {
	tip := m.tipOf(ctx, branch)
	m.refusedMu.Lock()
	if m.refused == nil {
		m.refused = map[string]string{}
	}
	m.refused[branch] = tip
	m.refusedMu.Unlock()

	why := "no merger agent is running"
	if reason == controlplane.RefusedAgentFailed {
		why = m.harnessName() + " could not resolve it"
	}
	mergerLog.Warnf("%s conflicts with main in %s and %s — main is unchanged and %s was NOT merged. "+
		"Its member must run `club sync`, resolve the conflict in its work tree, and sync again; "+
		"the merger tries %s again once it moves",
		branch, strings.Join(conflicted, ", "), why, branch, branch)
	m.publishRefused(ctx, controlplane.MergeRefusal{Branch: branch, SHA: tip, Reason: reason, Files: conflicted})
}

func (m *Merger) markersReported(mainSHA string) bool {
	m.refusedMu.Lock()
	defer m.refusedMu.Unlock()
	return mainSHA != "" && m.markersSeen == mainSHA
}

func (m *Merger) reportMarkers(ctx context.Context, marked []string) {
	mainSHA := m.tipOf(ctx, "main")
	m.refusedMu.Lock()
	m.markersSeen = mainSHA
	m.refusedMu.Unlock()
	mergerLog.Warnf("main carries leftover conflict markers in %s and no merger agent can heal them — main is left as it is. "+
		"The next member to run `club sync` gets these files in its work tree and must resolve them before its sync goes through",
		strings.Join(marked, ", "))
	m.publishRefused(ctx, controlplane.MergeRefusal{Branch: "main", SHA: mainSHA, Reason: controlplane.RefusedMarkersOnMain, Files: marked})
}

func (m *Merger) publishRefused(ctx context.Context, r controlplane.MergeRefusal) {
	if m.Control == nil || m.PIN == "" {
		return
	}
	m.Control.PublishEventBestEffort(ctx, m.PIN, controlplane.EventMergeRefused, r.Payload())
}

func (m *Merger) publishApplied(ctx context.Context, branch, intent, sha string, conflicts int) {
	if m.Control == nil || m.PIN == "" {
		return
	}
	m.Control.PublishEventBestEffort(ctx, m.PIN, controlplane.EventMergeApplied, map[string]any{
		"branch": branch, "intent": intent, "sha": sha, "conflicts": conflicts,
	})
}

func (m *Merger) afterMainAdvanced() {
	ctx := context.Background()
	if m.Mirror != nil {
		m.Mirror.Trigger(ctx)
	}
	m.publishConvergence(ctx)
	if out := m.Control.OutboxFor(m.PIN); out != nil {
		if err := out.FlushChange(ctx); err != nil {
			mergerLog.Debugf("could not publish main.advanced immediately: %v", err)
		}
	}
}

func (m *Merger) publishConvergence(ctx context.Context) {
	if m.Control == nil || m.PIN == "" || m.Host == nil {
		return
	}
	mainSHA, _ := sbGit.Output(ctx, m.Host.Bare, "rev-parse", "refs/heads/main")
	ahead, _ := m.Host.BranchesAheadOfMain(ctx)
	ahead, omitted := controlplane.TruncateBranchesAhead(ahead)
	sha := strings.TrimSpace(mainSHA)
	m.publishConvergenceRecord(ctx, controlplane.Convergence{
		MainSHA: sha, BranchesAhead: ahead, BranchesAheadOmitted: omitted,
	})
	mergerLog.Infof("tick — %d branch(es) ahead, main %s", len(ahead), shortSHA(sha))
}

func (m *Merger) publishConvergenceRecord(ctx context.Context, c controlplane.Convergence) {
	if out := m.Control.OutboxFor(m.PIN); out != nil {
		out.SetConvergence(c)
		return
	}
	m.Control.PutConvergenceBestEffort(ctx, m.PIN, c)
}

func (m *Merger) readIntent(ctx context.Context, branch string) string {
	out, err := sbGit.Output(ctx, m.Host.Bare, "log", "-1", "--format=%B", branch)
	if err != nil {
		return ""
	}
	return syncengine.ReadIntent(out)
}

func listConflicted(ctx context.Context, work string) []string {
	out, err := sbGit.Output(ctx, work, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			paths = append(paths, line)
		}
	}
	return paths
}

func writeFile(root, rel, body string) error {
	return writeFileOS(root, rel, body)
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	if sha == "" {
		return "(none)"
	}
	return sha
}
