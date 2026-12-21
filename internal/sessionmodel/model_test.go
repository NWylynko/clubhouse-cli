package sessionmodel_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/internal/testhome"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

const defaultChecks = "5"

func TestMain(m *testing.M) {
	flag.Parse()
	explicit := false
	flag.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "rapid.checks" })
	if _, env := os.LookupEnv("RAPID_CHECKS"); !explicit && !env {
		_ = flag.Set("rapid.checks", defaultChecks)
	}
	os.Exit(testhome.Run(m))
}

const pin = "model1"

var files = []string{"app.txt", "lib.txt"}

type coverage struct {
	steps, localConflicts, mergerResolves, refusals, handovers, rejoins, hostMoves, drains, stuckMerges int
}

var seen coverage

type member struct {
	name       string
	branch     string
	work       string
	mirror     string
	id         sbGit.Identity
	next       int
	gen        int
	mine       map[string]bool
	pending    map[string]bool
	synced     map[string]bool
	serves     bool
	mustResync bool
}

type model struct {
	ctx     context.Context
	root    string
	host    *canonical.Host
	merger  *conductor.Merger
	mergers int
	agentUp bool
	members []*member
	synced  map[string]bool
	onMain  map[string]bool
}

func TestSessionLifecycleModel(t *testing.T) {
	gittest.RequireBin(t)
	rapid.Check(t, func(rt *rapid.T) {
		m := newModel(rt, t.TempDir(), rapid.IntRange(2, 3).Draw(rt, "members"))
		rt.Repeat(map[string]func(*rapid.T){
			"edit":          m.edit,
			"editSync":      m.editSync,
			"sync":          m.sync,
			"refreshMirror": m.refreshMirror,
			"merge":         m.merge,
			"vanishRejoin":  m.vanishRejoin,
			"handover":      m.handover,
			"moveGitHost":   m.moveGitHost,
			"drain":         m.drain,
			"agentToggle":   m.agentToggle,
			"settle":        m.settle,
			"":              m.check,
		})
		m.settle(rt)
	})
	t.Logf("covered: %+v", seen)
}

func newModel(rt *rapid.T, dir string, n int) *model {
	ctx := context.Background()
	host, err := canonical.Create(ctx, filepath.Join(dir, "host"), pin)
	if err != nil {
		rt.Fatal(err)
	}
	m := &model{ctx: ctx, root: dir, host: host, agentUp: true, synced: map[string]bool{}, onMain: map[string]bool{}}
	m.newMerger(host)
	for i := range n {
		name := fmt.Sprintf("m%d", i)
		mb := &member{name: name, branch: "client/" + name, id: sbGit.SessionIdentity(name, pin),
			mine: map[string]bool{}, pending: map[string]bool{}, synced: map[string]bool{}}
		m.members = append(m.members, mb)
		m.join(rt, mb)
	}
	return m
}

func (m *model) newMerger(host *canonical.Host) {
	m.mergers++
	m.merger = &conductor.Merger{
		Host:    host,
		ID:      sbGit.SessionIdentity("conductor", pin),
		Harness: "model",
	}
	if m.agentUp {
		m.merger.Resolve = unionResolver
	}
}

func (m *model) join(rt *rapid.T, mb *member) {
	gen := mb.gen
	mb.gen++
	mb.work = filepath.Join(m.root, fmt.Sprintf("%s-%d", mb.name, gen), "work")
	mb.mirror = filepath.Join(m.root, fmt.Sprintf("%s-%d", mb.name, gen), "main")
	if err := syncengine.CloneClient(m.ctx, m.host.Bare, mb.work, mb.branch, mb.id); err != nil {
		rt.Fatalf("%s join: %v", mb.name, err)
	}
	if err := sbGit.Run(m.ctx, "", "clone", "--bare", m.host.Bare, mb.mirror); err != nil {
		rt.Fatalf("%s mirror: %v", mb.name, err)
	}
}

func (m *model) pick(rt *rapid.T) *member {
	names := make([]string, len(m.members))
	for i, mb := range m.members {
		names[i] = mb.name
	}
	return m.members[slices.Index(names, rapid.SampledFrom(names).Draw(rt, "member"))]
}

func (m *model) edit(rt *rapid.T) { m.editMember(rt, m.pick(rt)) }

func (m *model) editSync(rt *rapid.T) {
	mb := m.pick(rt)
	m.editMember(rt, mb)
	m.syncMember(rt, mb)
}

func (m *model) editMember(rt *rapid.T, mb *member) {
	file := rapid.SampledFrom([]string{files[0], files[0], files[1]}).Draw(rt, "file")
	tok := fmt.Sprintf("%s-%d", mb.name, mb.next)
	mb.next++
	path := filepath.Join(mb.work, file)
	body, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(body, tok+"\n"...), 0o644); err != nil {
		rt.Fatal(err)
	}
	mb.mine[tok], mb.pending[tok] = true, true
}

func (m *model) syncMember(rt *rapid.T, mb *member) {
	for attempt := 0; attempt < 3; attempt++ {
		_, err := syncengine.Sync(m.ctx, mb.work, mb.branch, "origin", mb.mirror, "model sync", mb.id)
		var conflict *syncengine.ConflictError
		if errors.As(err, &conflict) {
			seen.localConflicts++
			for _, f := range conflict.Files {
				path := filepath.Join(mb.work, f)
				body, rerr := os.ReadFile(path)
				if rerr != nil {
					rt.Fatal(rerr)
				}
				if werr := os.WriteFile(path, []byte(union(string(body))), 0o644); werr != nil {
					rt.Fatal(werr)
				}
			}
			m.concludeEmptyMerge(rt, mb)
			continue
		}
		if err != nil {
			rt.Fatalf("%s sync: %v", mb.name, err)
		}
		for tok := range workTokens(rt, mb.work) {
			m.synced[tok] = true
			mb.synced[tok] = true
		}
		clear(mb.pending)
		mb.mustResync = false
		return
	}
	rt.Fatalf("%s sync still conflicted after resolving three times", mb.name)
}

func (m *model) concludeEmptyMerge(rt *rapid.T, mb *member) {
	if _, err := os.Stat(filepath.Join(mb.work, ".git", "MERGE_HEAD")); err != nil {
		return
	}
	c := &sbGit.Cmd{Dir: mb.work, Env: mb.id.EnvVars()}
	if err := c.Run(m.ctx, "add", "-A"); err != nil {
		rt.Fatal(err)
	}
	if status, _ := c.Output(m.ctx, "status", "--porcelain"); strings.TrimSpace(status) != "" {
		return
	}
	seen.stuckMerges++
	if err := c.Run(m.ctx, "commit", "--no-edit"); err != nil {
		rt.Fatalf("%s conclude merge: %v", mb.name, err)
	}
}

func (m *model) sync(rt *rapid.T) { m.syncMember(rt, m.pick(rt)) }

func (m *model) refreshMirrorOf(rt *rapid.T, mb *member) {
	if mb.serves {
		return
	}
	if err := sbGit.Run(m.ctx, mb.mirror, "fetch", "origin", "+refs/heads/main:refs/heads/main"); err != nil {
		rt.Fatalf("%s refresh mirror: %v", mb.name, err)
	}
}

func (m *model) refreshMirror(rt *rapid.T) { m.refreshMirrorOf(rt, m.pick(rt)) }

func (m *model) merge(rt *rapid.T) {
	before := m.merger.HarnessCalls.Load()
	ahead, _ := m.host.BranchesAheadOfMain(m.ctx)
	if err := m.merger.Tick(m.ctx); err != nil {
		rt.Fatalf("merger tick: %v", err)
	}
	seen.mergerResolves += int(m.merger.HarnessCalls.Load() - before)
	after, _ := m.host.BranchesAheadOfMain(m.ctx)
	if m.merger.Resolve == nil && len(ahead) > 0 && len(after) == len(ahead) {
		seen.refusals++
		for _, mb := range m.members {
			if slices.Contains(after, mb.branch) {
				mb.mustResync = true
			}
		}
	}
}

func (m *model) drain(rt *rapid.T) {
	if !m.agentUp {
		return
	}
	seen.drains++
	for range 2*len(m.members) + 2 {
		m.merge(rt)
	}
	main := m.mainTokens(rt)
	for _, mb := range m.members {
		if mb.mustResync {
			continue
		}
		for tok := range mb.synced {
			if !main[tok] {
				rt.Fatalf("%s synced %s and nobody refused it, but the merger left it off main (main %v)", mb.name, tok, keys(main))
			}
		}
	}
}

func (m *model) moveGitHost(rt *rapid.T) {
	x := m.pick(rt)
	if x.serves {
		return
	}
	for _, mb := range m.members {
		if ahead, _ := m.host.BranchesAheadOfMain(m.ctx); slices.Contains(ahead, mb.branch) && mb != x {
			mb.mustResync = true
		}
	}
	if err := syncengine.CatchUp(m.ctx, m.host.Bare, x.mirror); err != nil {
		rt.Fatalf("catch-up to %s: %v", x.name, err)
	}
	_ = sbGit.Run(m.ctx, x.work, "push", "--quiet", x.mirror, "HEAD:refs/heads/"+x.branch)
	next, err := canonical.OpenAt(x.mirror, filepath.Join(m.root, fmt.Sprintf("merge-%d", m.mergers)), pin)
	if err != nil {
		rt.Fatal(err)
	}
	if err := next.EnsureWork(m.ctx); err != nil {
		rt.Fatal(err)
	}
	for _, mb := range m.members {
		mirror := mb.mirror
		if mb == x {
			mirror = ""
		}
		if err := syncengine.Repoint(m.ctx, mb.work, mirror, x.mirror, mb.id); err != nil {
			rt.Fatalf("%s repoint to %s: %v", mb.name, x.name, err)
		}
		mb.serves = mb == x
	}
	m.host = next
	m.newMerger(next)
	seen.hostMoves++
}

func (m *model) vanishRejoin(rt *rapid.T) {
	mb := m.pick(rt)
	if mb.serves || mb.mustResync {
		return
	}
	if err := os.RemoveAll(filepath.Dir(mb.work)); err != nil {
		rt.Fatal(err)
	}
	for tok := range mb.pending {
		delete(mb.mine, tok)
	}
	clear(mb.pending)
	m.join(rt, mb)
	seen.rejoins++
}

func (m *model) handover(rt *rapid.T) {
	next, err := canonical.OpenAt(m.host.Bare, filepath.Join(m.root, fmt.Sprintf("conductor-%d", m.mergers)), pin)
	if err != nil {
		rt.Fatal(err)
	}
	if err := next.EnsureWork(m.ctx); err != nil {
		rt.Fatal(err)
	}
	m.newMerger(next)
	seen.handovers++
}

func (m *model) agentToggle(rt *rapid.T) {
	m.agentUp = !m.agentUp
	m.merger.Resolve = nil
	if m.agentUp {
		m.merger.Resolve = unionResolver
	}
}

func (m *model) settle(rt *rapid.T) {
	for round := 0; round < 6; round++ {
		for _, mb := range m.members {
			m.refreshMirrorOf(rt, mb)
			m.syncMember(rt, mb)
		}
		for tick := 0; tick < 2*len(m.members); tick++ {
			m.merge(rt)
		}
		ahead, err := m.host.BranchesAheadOfMain(m.ctx)
		if err != nil {
			rt.Fatal(err)
		}
		main := m.mainTokens(rt)
		converged := len(ahead) == 0
		for _, mb := range m.members {
			converged = converged && sameSet(workTokens(rt, mb.work), main)
		}
		if converged {
			m.check(rt)
			if !sameSet(main, m.synced) {
				rt.Fatalf("settled main %v != everything synced %v", keys(main), keys(m.synced))
			}
			return
		}
	}
	ahead, _ := m.host.BranchesAheadOfMain(m.ctx)
	var trees []string
	for _, mb := range m.members {
		trees = append(trees, fmt.Sprintf("%s=%v", mb.name, keys(workTokens(rt, mb.work))))
	}
	rt.Fatalf("members did not converge after everyone synced six times: main=%v ahead=%v %s",
		keys(m.mainTokens(rt)), ahead, strings.Join(trees, " "))
}

func (m *model) check(rt *rapid.T) {
	seen.steps++
	main := m.mainTokens(rt)
	for tok := range m.onMain {
		if !main[tok] {
			rt.Fatalf("%s was on main and is gone (main now %v)", tok, keys(main))
		}
	}
	m.onMain = main

	onHub := maps(main)
	for _, mb := range m.members {
		for tok := range refTokens(m.ctx, m.host.Bare, mb.branch) {
			onHub[tok] = true
		}
	}
	for _, mb := range m.members {
		have := workTokens(rt, mb.work)
		for tok := range mb.synced {
			if !onHub[tok] && !have[tok] {
				rt.Fatalf("%s's synced %s is on neither the hub nor its work tree", mb.name, tok)
			}
		}
	}

	for _, mb := range m.members {
		have := workTokens(rt, mb.work)
		for tok := range mb.mine {
			if !have[tok] && !main[tok] {
				rt.Fatalf("%s's own %s is in neither its work tree nor main", mb.name, tok)
			}
		}
	}
}

func (m *model) mainTokens(rt *rapid.T) map[string]bool {
	out := map[string]bool{}
	for f, body := range refFiles(m.ctx, m.host.Bare, "main") {
		if strings.Contains(body, "<<<<<<<") || strings.Contains(body, ">>>>>>>") {
			rt.Fatalf("main carries conflict markers in %s:\n%s", f, body)
		}
		addTokens(out, body)
	}
	return out
}

func refTokens(ctx context.Context, repo, ref string) map[string]bool {
	out := map[string]bool{}
	for _, body := range refFiles(ctx, repo, ref) {
		addTokens(out, body)
	}
	return out
}

func refFiles(ctx context.Context, repo, ref string) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		if body, err := sbGit.Output(ctx, repo, "show", ref+":"+f); err == nil {
			out[f] = body
		}
	}
	return out
}

func workTokens(rt *rapid.T, work string) map[string]bool {
	out := map[string]bool{}
	for _, f := range files {
		body, err := os.ReadFile(filepath.Join(work, f))
		if err != nil && !os.IsNotExist(err) {
			rt.Fatal(err)
		}
		addTokens(out, string(body))
	}
	return out
}

func addTokens(into map[string]bool, body string) {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "m") && strings.Contains(line, "-") {
			into[line] = true
		}
	}
}

func unionResolver(ctx context.Context, workDir, branch, intent string, conflicted []string) (map[string]string, error) {
	out := map[string]string{}
	for _, f := range conflicted {
		body, err := os.ReadFile(filepath.Join(workDir, f))
		if err != nil {
			return nil, err
		}
		out[f] = union(string(body))
	}
	return out, nil
}

func union(body string) string {
	var kept []string
	seen := map[string]bool{}
	inBase := false
	for _, line := range strings.SplitAfter(body, "\n") {
		switch {
		case strings.HasPrefix(line, "<<<<<<< "), strings.HasPrefix(line, ">>>>>>> "):
			inBase = false
			continue
		case strings.HasPrefix(line, "||||||| "):
			inBase = true
			continue
		case strings.TrimRight(line, "\n") == "=======":
			inBase = false
			continue
		}
		if inBase || line == "" || seen[line] {
			continue
		}
		seen[line] = true
		kept = append(kept, line)
	}
	return strings.Join(kept, "")
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func maps(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k := range in {
		out[k] = true
	}
	return out
}

func keys(s map[string]bool) []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
