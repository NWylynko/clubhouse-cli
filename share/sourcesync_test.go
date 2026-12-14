package share

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/contracts"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

const myAgents = "# My project\n\nUse pnpm.\n"

type fakeSession struct {
	src, bare, work string
	source          Source
}

func isolatedHome(t *testing.T) {
	t.Helper()
	if os.Getenv("CLUB_HOME") == "" {
		if prefix, err := sbGit.Prefix(); err == nil {
			t.Setenv("CLUB_HOME", filepath.Dir(filepath.Dir(prefix)))
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
}

func newTwoWaySession(t *testing.T) fakeSession {
	t.Helper()
	ctx := context.Background()
	isolatedHome(t)
	src := newRepo(t, map[string]string{"AGENTS.md": myAgents, "CLAUDE.md": "Be terse.\n", "a.js": "a\n", "b.js": "b\n", ".gitignore": ".env.local\n"})
	root := t.TempDir()
	host, err := canonical.CreateFromRepo(ctx, filepath.Join(root, canonical.BareDir), filepath.Join(root, canonical.WorkDir), "abc123", src, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := conductor.WriteContracts(ctx, host, sbGit.SessionIdentity("club", "abc123")); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "member")
	gitIn(t, "", "clone", "-q", host.Bare, work)
	gitIn(t, work, "checkout", "-q", "-b", "client/me")
	return fakeSession{src: src, bare: host.Bare, work: work, source: Source{Dir: src, Branch: "main", TwoWay: true}}
}

func teammateLands(t *testing.T, bare, rel, body string) {
	t.Helper()
	mate := t.TempDir()
	gitIn(t, "", "clone", "-q", bare, mate)
	writeFiles(t, mate, map[string]string{rel: body})
	gitIn(t, mate, "add", "-A")
	gitIn(t, mate, "commit", "-q", "-m", "teammate: "+rel)
	gitIn(t, mate, "push", "-q", "origin", "HEAD:main")
}

func mergerLands(t *testing.T, work string) {
	t.Helper()
	gitIn(t, work, "fetch", "-q", "origin")
	gitIn(t, work, "merge", "-q", "--no-edit", "origin/main")
	gitIn(t, work, "push", "-q", "origin", "HEAD:main")
	gitIn(t, work, "fetch", "-q", "origin")
}

func folderState(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(gitIn(t, dir, "rev-parse", "HEAD"))
	b.WriteString(gitIn(t, dir, "for-each-ref"))
	b.WriteString(gitIn(t, dir, "symbolic-ref", "HEAD"))
	b.WriteString(gitIn(t, dir, "status", "--porcelain=v1", "--untracked-files=all", "--ignored"))
	idx, _ := os.ReadFile(filepath.Join(dir, ".git", "index"))
	fmt.Fprintf(&b, "index %x\n", sha256.Sum256(idx))
	var files []string
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() && info.Name() == ".git" {
			return filepath.SkipDir
		}
		if !info.IsDir() {
			body, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(dir, p)
			files = append(files, fmt.Sprintf("%s %x %v", rel, sha256.Sum256(body), info.Mode()))
		}
		return nil
	})
	sort.Strings(files)
	b.WriteString(strings.Join(files, "\n"))
	return b.String()
}

func up(t *testing.T, s fakeSession) Snapshot {
	t.Helper()
	ctx := context.Background()
	if err := CheckBranch(ctx, s.source); err != nil {
		t.Fatal(err)
	}
	snap, err := TakeSnapshot(ctx, s.src)
	if err != nil {
		t.Fatal(err)
	}
	if err := PushToWork(ctx, s.src, s.work, snap.Commit, IncomingRef); err != nil {
		t.Fatal(err)
	}
	if secrets, err := SecretsIncoming(ctx, s.work); err != nil || len(secrets) > 0 {
		t.Fatalf("secrets incoming: %v %v", secrets, err)
	}
	if err := MergeIncoming(ctx, s.work, testID); err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestSyncingUpLeavesTheSourceFoldersTreeIndexAndHeadExactlyAsTheyWere(t *testing.T) {
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"a.js": "a committed\n"})
	gitIn(t, s.src, "commit", "-qam", "my commit")
	writeFiles(t, s.src, map[string]string{"b.js": "b uncommitted\n", "new.js": "new\n", ".env.local": "S=1\n", ".npmrc": "//r/:_authToken=x\n"})
	gitIn(t, s.src, "add", "new.js")
	before := folderState(t, s.src)

	snap := up(t, s)

	if after := folderState(t, s.src); after != before {
		t.Fatalf("syncing up changed the source folder:\nbefore:\n%s\n\nafter:\n%s", before, after)
	}
	if !snap.Uncommitted || !reflect.DeepEqual(snap.LeftOut, []string{".npmrc"}) {
		t.Fatalf("snapshot %+v", snap)
	}
	for rel, want := range map[string]string{"a.js": "a committed\n", "b.js": "b uncommitted\n", "new.js": "new\n"} {
		if body, _ := os.ReadFile(filepath.Join(s.work, rel)); string(body) != want {
			t.Fatalf("%s in the session work tree = %q, want %q", rel, body, want)
		}
	}
	for _, secret := range []string{".env.local", ".npmrc"} {
		if _, err := os.Stat(filepath.Join(s.work, secret)); err == nil {
			t.Fatalf("%s reached the session", secret)
		}
	}
	if err := gitErr(s.work, "merge-base", "--is-ancestor", gitIn(t, s.src, "rev-parse", "HEAD")[:40], "HEAD"); err != nil {
		t.Fatal("their real commit is in the member branch's history")
	}
}

func gitErr(dir string, args ...string) error {
	return (&sbGit.Cmd{Dir: dir}).Run(context.Background(), args...)
}

func TestSyncingDownMergesTeammatesWorkIntoTheirBranchAndKeepsTheirAgentsFile(t *testing.T) {
	ctx := context.Background()
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"a.js": "a mine\n"})
	gitIn(t, s.src, "commit", "-qam", "mine")
	mine := strings.TrimSpace(gitIn(t, s.src, "rev-parse", "HEAD"))
	up(t, s)
	mergerLands(t, s.work)
	teammateLands(t, s.bare, "t.js", "teammate\n")
	gitIn(t, s.work, "fetch", "-q", "origin")

	d, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", nil)
	if err != nil || d.Merged == "" {
		t.Fatalf("merge down: %+v %v", d, err)
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "t.js")); string(body) != "teammate\n" {
		t.Fatal("teammates' work came into the folder")
	}
	if err := gitErr(s.src, "merge-base", "--is-ancestor", mine, "HEAD"); err != nil {
		t.Fatal("their history was rewritten")
	}
	agents, _ := os.ReadFile(filepath.Join(s.src, "AGENTS.md"))
	rest := strings.TrimPrefix(string(agents), myAgents)
	if rest == string(agents) || !strings.HasPrefix(rest, "\n"+contracts.SectionBegin+"\n") || !strings.HasSuffix(rest, contracts.SectionEnd+"\n") ||
		strings.Count(rest, contracts.SectionBegin) != 1 {
		t.Fatalf("their AGENTS.md should be their content plus only the marked section:\n%s", agents)
	}
	claude, _ := os.ReadFile(filepath.Join(s.src, "CLAUDE.md"))
	if !strings.HasPrefix(string(claude), "Be terse.\n\n"+contracts.SectionBegin) {
		t.Fatalf("CLAUDE.md:\n%s", claude)
	}
	if st := strings.TrimSpace(gitIn(t, s.src, "status", "--porcelain")); st != "" {
		t.Fatalf("a clean merge leaves a clean folder: %s", st)
	}
	again, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", nil)
	if err != nil || !again.UpToDate {
		t.Fatalf("a second sync has nothing to bring: %+v %v", again, err)
	}
}

func TestSyncingDownStopsWhenTeammatesWorkTouchesAFileWithUncommittedEdits(t *testing.T) {
	ctx := context.Background()
	s := newTwoWaySession(t)
	teammateLands(t, s.bare, "b.js", "teammate b\n")
	gitIn(t, s.work, "fetch", "-q", "origin")
	writeFiles(t, s.src, map[string]string{"b.js": "my uncommitted b\n"})
	before := folderState(t, s.src)
	_, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", nil)
	var stop *StopError
	if !errors.As(err, &stop) || !strings.Contains(stop.Msg, "b.js") || !strings.Contains(stop.Msg, "git commit") {
		t.Fatalf("want a clear stop naming b.js, got %v", err)
	}
	if after := folderState(t, s.src); after != before {
		t.Fatal("a stopped sync must not change the folder")
	}
}

func TestAnAgentsMdConflictGoesToTheAgentAndWithoutOneIsHandedBack(t *testing.T) {
	ctx := context.Background()
	s := newTwoWaySession(t)
	gitIn(t, s.work, "fetch", "-q", "origin")
	writeFiles(t, s.src, map[string]string{"AGENTS.md": myAgents + "Also: never use tabs.\n"})
	gitIn(t, s.src, "commit", "-qam", "my rule")
	head := strings.TrimSpace(gitIn(t, s.src, "rev-parse", "HEAD"))

	d, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", nil)
	var stop *StopError
	if !errors.As(err, &stop) || !reflect.DeepEqual(d.Conflicted, []string{"AGENTS.md"}) ||
		!strings.Contains(stop.Msg, "git merge --abort") || !strings.Contains(stop.Msg, "git commit") {
		t.Fatalf("no agent: hand the conflict back with instructions, got %+v %v", d, err)
	}
	if _, err := os.Stat(filepath.Join(s.src, ".git", "MERGE_HEAD")); err != nil {
		t.Fatal("the folder is left mid-merge, in the normal git conflict state")
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "AGENTS.md")); !strings.Contains(string(body), "<<<<<<< ") {
		t.Fatal("conflict markers are in the file")
	}
	if err := CheckBranch(ctx, s.source); err == nil {
		t.Fatal("a sync mid-merge stops and says so")
	}
	gitIn(t, s.src, "merge", "--abort")
	if got := strings.TrimSpace(gitIn(t, s.src, "rev-parse", "HEAD")); got != head {
		t.Fatal("git merge --abort gets them back where they were")
	}

	var asked []string
	broken := func(ctx context.Context, dir string, conflicted []string) (map[string]string, error) {
		return map[string]string{"AGENTS.md": "<<<<<<< still broken\n"}, nil
	}
	if _, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", broken); !errors.As(err, &stop) {
		t.Fatalf("an agent that leaves markers falls back to handing it back: %v", err)
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "AGENTS.md")); !strings.Contains(string(body), "<<<<<<< ") || strings.Contains(string(body), "still broken") {
		t.Fatalf("the real git conflict is restored, not the agent's broken file:\n%s", body)
	}
	gitIn(t, s.src, "merge", "--abort")

	agent := func(ctx context.Context, dir string, conflicted []string) (map[string]string, error) {
		asked = conflicted
		body, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
		ours := strings.SplitN(strings.SplitN(string(body), "=======\n", 2)[0], "<<<<<<< HEAD\n", 2)
		theirs := strings.SplitN(strings.SplitN(string(body), "=======\n", 2)[1], ">>>>>>> ", 2)[0]
		return map[string]string{"AGENTS.md": ours[0] + ours[1] + "\n" + theirs}, nil
	}
	d, err = MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", agent)
	if err != nil || !reflect.DeepEqual(d.Resolved, []string{"AGENTS.md"}) || !reflect.DeepEqual(asked, []string{"AGENTS.md"}) {
		t.Fatalf("with an agent the conflict is resolved and committed: %+v %v", d, err)
	}
	body, _ := os.ReadFile(filepath.Join(s.src, "AGENTS.md"))
	if !strings.Contains(string(body), "never use tabs") || !strings.Contains(string(body), contracts.SectionBegin) {
		t.Fatalf("resolved AGENTS.md keeps both:\n%s", body)
	}
	if err := gitErr(s.src, "merge-base", "--is-ancestor", head, "HEAD"); err != nil {
		t.Fatal("their history was rewritten")
	}
	if st := strings.TrimSpace(gitIn(t, s.src, "status", "--porcelain")); st != "" {
		t.Fatalf("after the agent's merge the folder is clean: %s", st)
	}
}

func TestSyncStopsOnAnotherBranchOrADetachedHead(t *testing.T) {
	ctx := context.Background()
	s := newTwoWaySession(t)
	gitIn(t, s.src, "checkout", "-q", "-b", "experiment")
	if err := CheckBranch(ctx, s.source); err == nil || !strings.Contains(err.Error(), "git switch main") {
		t.Fatalf("another branch: %v", err)
	}
	gitIn(t, s.src, "checkout", "-q", "--detach")
	if err := CheckBranch(ctx, s.source); err == nil || !strings.Contains(err.Error(), "detached") {
		t.Fatalf("detached: %v", err)
	}
}

func TestASecretCommittedAfterTheStartIsCaughtBeforeAnythingIsShared(t *testing.T) {
	ctx := context.Background()
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{".env": "S=1\n"})
	gitIn(t, s.src, "add", "-f", ".env")
	gitIn(t, s.src, "commit", "-qm", "oops")
	gitIn(t, s.src, "rm", "-q", "--cached", ".env")
	gitIn(t, s.src, "commit", "-qm", "untrack it")
	snap, err := TakeSnapshot(ctx, s.src)
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, s.work, "fetch", "-q", "origin")
	if err := PushToWork(ctx, s.src, s.work, snap.Commit, IncomingRef); err != nil {
		t.Fatal(err)
	}
	if got, err := SecretsIncoming(ctx, s.work); err != nil || !reflect.DeepEqual(got, []string{".env"}) {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestOneWaySyncCarriesChangesUpAndNeverTouchesTheFolder(t *testing.T) {
	ctx := context.Background()
	isolatedHome(t)
	src := newRepo(t, map[string]string{"a.js": "a\n", ".env": "COMMITTED=1\n"})
	tip := strings.TrimSpace(gitIn(t, src, "rev-parse", "HEAD"))
	root := t.TempDir()
	host, err := canonical.CreateAt(ctx, filepath.Join(root, canonical.BareDir), filepath.Join(root, canonical.WorkDir), "abc123")
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, host.Work, map[string]string{"a.js": "a\n"})
	gitIn(t, host.Work, "add", "-A")
	gitIn(t, host.Work, "commit", "-qm", "seed from src")
	gitIn(t, host.Work, "push", "-q", "origin", "main")
	teammateLands(t, host.Bare, "t.js", "teammate\n")
	work := filepath.Join(root, "member")
	gitIn(t, "", "clone", "-q", host.Bare, work)
	gitIn(t, work, "checkout", "-q", "-b", "client/me")
	src2 := Source{Dir: src, Branch: "main", Base: tip}

	writeFiles(t, src, map[string]string{"a.js": "a edited\n", "c.js": "c\n", ".env": "CHANGED=1\n"})
	before := folderState(t, src)
	snap, err := TakeSnapshot(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if err := PushToWork(ctx, src, work, snap.Commit, IncomingRef); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyOneWay(ctx, src, work, src2, snap, testID); err != nil {
		t.Fatal(err)
	}
	if after := folderState(t, src); after != before {
		t.Fatal("a one-way sync changed the source folder")
	}
	for rel, want := range map[string]string{"a.js": "a edited\n", "c.js": "c\n", "t.js": "teammate\n"} {
		if body, _ := os.ReadFile(filepath.Join(work, rel)); string(body) != want {
			t.Fatalf("%s = %q, want %q", rel, body, want)
		}
	}
	if _, err := os.Stat(filepath.Join(work, ".env")); err == nil {
		t.Fatal(".env reached the session")
	}

	snap2, _ := TakeSnapshot(ctx, src)
	_ = PushToWork(ctx, src, work, snap2.Commit, IncomingRef)
	if next, err := ApplyOneWay(ctx, src, work, src2, snap2, testID); err != nil || next != "" {
		t.Fatalf("nothing new since the last sync: %q %v", next, err)
	}
}

func TestFindSourceMatchesTheRecordedFolder(t *testing.T) {
	sessions := t.TempDir()
	folder := t.TempDir()
	if err := SaveSource(filepath.Join(sessions, "abc123"), Source{Dir: folder, Branch: "main", TwoWay: true}); err != nil {
		t.Fatal(err)
	}
	pin, src, ok := FindSource(sessions, folder)
	if !ok || pin != "abc123" || !src.TwoWay || src.Branch != "main" {
		t.Fatalf("got %q %+v %v", pin, src, ok)
	}
	if _, _, ok := FindSource(sessions, t.TempDir()); ok {
		t.Fatal("another folder is not a source")
	}
}

func TestTheStartHintSaysExactlyWhatSyncDoes(t *testing.T) {
	two := SyncHint(3, true)
	if !strings.HasPrefix(two, "3 uncommitted changes stay on this machine for now.") ||
		!strings.Contains(two, "teammates' merged work comes back into this folder") {
		t.Fatalf("two-way: %q", two)
	}
	one := SyncHint(0, false)
	if !strings.Contains(one, "one-way") || !strings.Contains(one, "club open") || strings.Contains(one, "comes back") {
		t.Fatalf("one-way: %q", one)
	}
}
