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
	"github.com/nwylynko/clubhouse-cli/update"
)

const myAgents = "# My project\n\nUse pnpm.\n"

type fakeSession struct {
	src, bare, work string
	source          Source
	prev            *string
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
	return fakeSession{src: src, bare: host.Bare, work: work, source: Source{Dir: src, Branch: "main", TwoWay: true}, prev: new(string)}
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
	snap, err := TakeSnapshot(ctx, s.src, *s.prev)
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
	*s.prev = snap.Commit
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

	d, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", "", nil)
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
	again, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", "", nil)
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
	_, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", "", nil)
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

	d, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", "", nil)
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
	if _, err := MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", "", broken); !errors.As(err, &stop) {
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
	d, err = MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", "", agent)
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
	snap, err := TakeSnapshot(ctx, s.src, "")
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
	gitIn(t, src, "add", "c.js")
	before := folderState(t, src)
	snap, err := TakeSnapshot(ctx, src, "")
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

	snap2, _ := TakeSnapshot(ctx, src, "")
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

func syncOnce(t *testing.T, s fakeSession) (Down, error) {
	t.Helper()
	ctx := context.Background()
	snap := up(t, s)
	gitIn(t, s.work, "fetch", "-q", "origin")
	gitIn(t, s.work, "merge", "-q", "--no-edit", "origin/main")
	return MergeDown(ctx, s.src, s.work, "refs/remotes/origin/main", "abc123", snap.Commit, nil)
}

func mustSync(t *testing.T, s fakeSession) Down {
	t.Helper()
	d, err := syncOnce(t, s)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	return d
}

func TestSyncingAgainWithTheSameUncommittedEditsBringsTeammatesWorkIn(t *testing.T) {
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"b.js": "my uncommitted b\n"})
	mustSync(t, s)
	mergerLands(t, s.work)
	teammateLands(t, s.bare, "t.js", "teammate\n")

	d := mustSync(t, s)

	if d.Merged == "" {
		t.Fatalf("teammates' work should have come in: %+v", d)
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "t.js")); string(body) != "teammate\n" {
		t.Fatal("teammate's file did not arrive")
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "b.js")); string(body) != "my uncommitted b\n" {
		t.Fatalf("their edit was not kept: %q", body)
	}
	if st := gitIn(t, s.src, "status", "--porcelain"); st != " M b.js\n" {
		t.Fatalf("their edit should still be an uncommitted edit, and nothing else: %q", st)
	}
	if body := gitIn(t, s.src, "show", "HEAD:b.js"); body != "b\n" {
		t.Fatalf("their uncommitted edit was committed for them: %q", body)
	}
}

func TestStagedAndUntrackedWorkSurvivesBringingTeammatesWorkIn(t *testing.T) {
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"a.js": "a staged\n", "new.js": "untracked\n"})
	gitIn(t, s.src, "add", "a.js")
	mustSync(t, s)
	mergerLands(t, s.work)
	teammateLands(t, s.bare, "t.js", "teammate\n")

	if d := mustSync(t, s); d.Merged == "" {
		t.Fatalf("teammates' work should have come in: %+v", d)
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "t.js")); string(body) != "teammate\n" {
		t.Fatal("teammate's file did not arrive")
	}
	if st := gitIn(t, s.src, "status", "--porcelain"); st != "M  a.js\n?? new.js\n" {
		t.Fatalf("staged and untracked work should be exactly as it was: %q", st)
	}
}

func TestEditingTheSameFileAcrossSyncsNeverConflictsWithYourself(t *testing.T) {
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"b.js": "b v1\n"})
	mustSync(t, s)
	mergerLands(t, s.work)
	writeFiles(t, s.src, map[string]string{"b.js": "b v2\n"})
	teammateLands(t, s.bare, "t.js", "teammate\n")

	mustSync(t, s)

	if body, _ := os.ReadFile(filepath.Join(s.work, "b.js")); string(body) != "b v2\n" {
		t.Fatalf("the session should have their latest b.js: %q", body)
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "b.js")); string(body) != "b v2\n" {
		t.Fatalf("their latest edit must stay in the folder: %q", body)
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "t.js")); string(body) != "teammate\n" {
		t.Fatal("teammate's file did not arrive")
	}
	mergerLands(t, s.work)
	writeFiles(t, s.src, map[string]string{"b.js": "b v3\n"})
	mustSync(t, s)
	if body, _ := os.ReadFile(filepath.Join(s.src, "b.js")); string(body) != "b v3\n" {
		t.Fatalf("third round: %q", body)
	}
}

func TestCommittingAfterASyncNeverConflictsWithYourOwnSyncedEdits(t *testing.T) {
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"b.js": "b v1\n"})
	mustSync(t, s)
	mergerLands(t, s.work)
	writeFiles(t, s.src, map[string]string{"b.js": "b v2\n"})
	gitIn(t, s.src, "commit", "-qam", "b v2")
	mine := strings.TrimSpace(gitIn(t, s.src, "rev-parse", "HEAD"))
	teammateLands(t, s.bare, "t.js", "teammate\n")

	mustSync(t, s)

	if body, _ := os.ReadFile(filepath.Join(s.src, "b.js")); string(body) != "b v2\n" {
		t.Fatalf("their committed b.js: %q", body)
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "t.js")); string(body) != "teammate\n" {
		t.Fatal("teammate's file did not arrive")
	}
	if err := gitErr(s.src, "merge-base", "--is-ancestor", mine, "HEAD"); err != nil {
		t.Fatal("their history was rewritten")
	}
	if st := strings.TrimSpace(gitIn(t, s.src, "status", "--porcelain")); st != "" {
		t.Fatalf("folder should be clean: %s", st)
	}
}

func TestATeammateChangingAFileYouAreEditingStopsAndSaysSo(t *testing.T) {
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"b.js": "b v1\n"})
	mustSync(t, s)
	mergerLands(t, s.work)
	mate := t.TempDir()
	gitIn(t, "", "clone", "-q", s.bare, mate)
	writeFiles(t, mate, map[string]string{"b.js": "b v1\nteammate line\n"})
	gitIn(t, mate, "commit", "-qam", "teammate edits b")
	gitIn(t, mate, "push", "-q", "origin", "HEAD:main")

	snap := up(t, s)
	gitIn(t, s.work, "fetch", "-q", "origin")
	before := folderState(t, s.src)
	_, err := MergeDown(context.Background(), s.src, s.work, "refs/remotes/origin/main", "abc123", snap.Commit, nil)
	var stop *StopError
	if !errors.As(err, &stop) || !strings.Contains(stop.Msg, "b.js") || !strings.Contains(stop.Msg, "teammates changed") {
		t.Fatalf("want a stop saying teammates changed b.js, got %v", err)
	}
	if after := folderState(t, s.src); after != before {
		t.Fatal("a stopped sync must not change the folder")
	}

	gitIn(t, s.src, "commit", "-qam", "b v1")
	if d := mustSync(t, s); d.Merged == "" {
		t.Fatalf("after committing, as the message says, teammates' work should come in: %+v", d)
	}
	if body, _ := os.ReadFile(filepath.Join(s.src, "b.js")); string(body) != "b v1\nteammate line\n" {
		t.Fatalf("b.js after the merge: %q", body)
	}
	if st := strings.TrimSpace(gitIn(t, s.src, "status", "--porcelain")); st != "" {
		t.Fatalf("folder should be clean: %s", st)
	}
}

func TestDiscardingSyncedEditsLocallyIsCaughtBeforeTheyLeaveTheSession(t *testing.T) {
	ctx := context.Background()
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"b.js": "b v1\n", "new.js": "new\n"})
	gitIn(t, s.src, "add", "new.js")
	mustSync(t, s)
	mergerLands(t, s.work)
	teammateLands(t, s.bare, "t.js", "builds on b v1\n")
	gitIn(t, s.work, "fetch", "-q", "origin")

	for _, tc := range []struct {
		name string
		edit func()
		want []string
	}{
		{"nothing changed", func() {}, nil},
		{"edited further", func() { writeFiles(t, s.src, map[string]string{"b.js": "b v2\n"}) }, nil},
		{"discarded", func() {
			gitIn(t, s.src, "checkout", "--", "b.js")
			_ = os.Remove(filepath.Join(s.src, "new.js"))
		}, []string{"b.js", "new.js"}},
	} {
		tc.edit()
		snap, err := TakeSnapshot(ctx, s.src, *s.prev)
		if err != nil {
			t.Fatal(err)
		}
		if got := UndoneSynced(ctx, s.src, *s.prev, snap.Commit); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: undone = %v, want %v", tc.name, got, tc.want)
		}
	}

	gitIn(t, s.src, "checkout", "--", ".")
	writeFiles(t, s.src, map[string]string{"b.js": "b v1\n", "new.js": "new\n"})
	gitIn(t, s.src, "add", "-A")
	gitIn(t, s.src, "commit", "-qm", "commit what I synced")
	snap, _ := TakeSnapshot(ctx, s.src, *s.prev)
	if got := UndoneSynced(ctx, s.src, *s.prev, snap.Commit); got != nil {
		t.Fatalf("committing the synced edits undoes nothing: %v", got)
	}
}

func TestWithoutTheCheckADiscardTravelsUpAndRemovesTheEditFromTheSession(t *testing.T) {
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"b.js": "b v1\n"})
	mustSync(t, s)
	mergerLands(t, s.work)
	gitIn(t, s.src, "checkout", "--", "b.js")

	mustSync(t, s)

	if body, _ := os.ReadFile(filepath.Join(s.work, "b.js")); string(body) != "b\n" {
		t.Fatalf("session b.js = %q", body)
	}
}

func TestSyncLeavesNewUntrackedFilesOutAndSaysWhich(t *testing.T) {
	s := newTwoWaySession(t)
	writeFiles(t, s.src, map[string]string{"b.js": "b edited\n", "added.js": "added\n", "club.log": "log\n", "scratch/notes.txt": "notes\n", ".npmrc": "//r/:_authToken=x\n"})
	gitIn(t, s.src, "add", "added.js")
	gitIn(t, s.src, "mv", "a.js", "moved.js")
	before := folderState(t, s.src)

	snap := up(t, s)

	if after := folderState(t, s.src); after != before {
		t.Fatal("syncing up changed the source folder")
	}
	for rel, want := range map[string]string{"b.js": "b edited\n", "added.js": "added\n", "moved.js": "a\n"} {
		if body, _ := os.ReadFile(filepath.Join(s.work, rel)); string(body) != want {
			t.Fatalf("%s in the session = %q, want %q", rel, body, want)
		}
	}
	for _, rel := range []string{"club.log", "scratch/notes.txt", ".npmrc", "a.js"} {
		if _, err := os.Stat(filepath.Join(s.work, rel)); err == nil {
			t.Fatalf("untracked %s reached the session", rel)
		}
	}
	if !reflect.DeepEqual(snap.NotSynced, []string{"club.log", "scratch/notes.txt"}) || !reflect.DeepEqual(snap.LeftOut, []string{".npmrc"}) {
		t.Fatalf("not synced %v, left out %v", snap.NotSynced, snap.LeftOut)
	}
	if got := NotSyncedLine(snap.NotSynced); got != "not synced: 2 new files: club.log, scratch/notes.txt — `git add` them to share them" {
		t.Fatalf("line %q", got)
	}
}

func TestTheNotSyncedLineStaysShort(t *testing.T) {
	if got := NotSyncedLine(nil); got != "" {
		t.Fatalf("%q", got)
	}
	if got := NotSyncedLine([]string{"a"}); got != "not synced: 1 new file: a — `git add` it to share it" {
		t.Fatalf("%q", got)
	}
	got := NotSyncedLine([]string{"a", "b", "c", "d", "e", "f", "g"})
	if got != "not synced: 7 new files: a, b, c, d, e and 2 more — `git add` them to share them" {
		t.Fatalf("%q", got)
	}
}

func TestThroughNpxEveryHintNamesTheCommandThatRuns(t *testing.T) {
	ctx := context.Background()
	s := newTwoWaySession(t)
	gitIn(t, s.src, "checkout", "-q", "-b", "experiment")

	t.Setenv(update.InvokedEnv, "npx clubhouse.sh")
	branch := CheckBranch(ctx, s.source)
	for name, got := range map[string]string{
		"two-way start hint": SyncHint(1, true),
		"one-way start hint": SyncHint(0, false),
		"wrong branch":       fmt.Sprint(branch),
	} {
		if strings.Contains(got, "`club ") || !strings.Contains(got, "`npx clubhouse.sh ") {
			t.Errorf("%s, run through npx, must name npx clubhouse.sh, not club: %q", name, got)
		}
	}
	if !strings.Contains(SyncHint(0, false), "`npx clubhouse.sh open`") {
		t.Errorf("one-way hint: %q", SyncHint(0, false))
	}

	t.Setenv(update.InvokedEnv, "clubhouse.sh")
	if got := SyncHint(0, true); !strings.Contains(got, "`club sync`") {
		t.Errorf("an npm -g install has club on PATH, so the hint says club: %q", got)
	}
}
