package conductor_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/logx"
)

type eventLog struct {
	mu     sync.Mutex
	events []controlplane.EventPost
}

func (l *eventLog) of(kind string) []controlplane.EventPost {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []controlplane.EventPost
	for _, e := range l.events {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func eventRecordingControl(t *testing.T) (*controlplane.Client, *eventLog) {
	t.Helper()
	log := &eventLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/events") {
			body, _ := io.ReadAll(r.Body)
			var e controlplane.EventPost
			if err := json.Unmarshal(body, &e); err == nil {
				if e.Kind == controlplane.EventMergeRefused {
					if err := controlplane.ValidateMergeRefusedPayload(e.Payload); err != nil {
						t.Errorf("merger published an event the control plane would refuse: %v\n%s", err, body)
					}
				}
				log.mu.Lock()
				log.events = append(log.events, e)
				log.mu.Unlock()
			}
		}
		w.WriteHeader(204)
	}))
	t.Cleanup(srv.Close)
	return controlplane.NewClient(srv.URL), log
}

type conflictFixture struct {
	ctx   context.Context
	box   *canonical.Host
	seed  string
	sc    *sbGit.Cmd
	alice string
	ac    *sbGit.Cmd
}

func newConflictFixture(t *testing.T, pin string) *conflictFixture {
	t.Helper()
	gittest.RequireBin(t)
	ctx := context.Background()
	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { box.Close(ctx) })

	f := &conflictFixture{ctx: ctx, box: box}
	f.seed = filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, f.seed); err != nil {
		t.Fatal(err)
	}
	f.sc = &sbGit.Cmd{Dir: f.seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	writeCommitPush(t, ctx, f.sc, f.seed, "app.txt", "base line\n", "seed", "main")

	f.alice = filepath.Join(t.TempDir(), "alice")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, f.alice); err != nil {
		t.Fatal(err)
	}
	f.ac = &sbGit.Cmd{Dir: f.alice, Env: sbGit.SessionIdentity("alice", pin).EnvVars()}
	if err := f.ac.Run(ctx, "checkout", "-B", "client/alice", "origin/main"); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, ctx, f.ac, f.alice, "app.txt", "alice line\n", "alice edit", "client/alice")
	writeCommitPush(t, ctx, f.sc, f.seed, "app.txt", "main line\n", "main edit", "main")
	return f
}

func (f *conflictFixture) mainSHA(t *testing.T) string {
	t.Helper()
	out, err := sbGit.Output(f.ctx, f.box.Bare, "rev-parse", "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func captureRefuseLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	logx.SetOutput(&buf)
	prev := logx.SetLevel(logx.LevelInfo)
	t.Cleanup(func() {
		logx.SetOutput(os.Stderr)
		logx.SetLevel(prev)
	})
	return &buf
}

func TestMergerWithoutHarnessRefusesAConflictingBranchAndLeavesMainAlone(t *testing.T) {
	f := newConflictFixture(t, "rfs001")
	client, events := eventRecordingControl(t)
	logs := captureRefuseLog(t)
	before := f.mainSHA(t)

	merger := &conductor.Merger{Host: f.box, ID: sbGit.SessionIdentity("conductor", "rfs001"), Control: client, PIN: "rfs001"}
	for i := 0; i < 3; i++ {
		if err := merger.Tick(f.ctx); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}

	if got := f.mainSHA(t); got != before {
		t.Fatalf("main moved from %s to %s on a conflicting merge with no merger agent", before, got)
	}
	if got := readMain(f.ctx, t, f.box, "app.txt"); got != "main line\n" {
		t.Fatalf("main's side of the conflict was overwritten: %q", got)
	}
	refused := events.of(controlplane.EventMergeRefused)
	if len(refused) != 1 {
		t.Fatalf("want exactly one %s event over three ticks (no retry until the branch moves), got %d", controlplane.EventMergeRefused, len(refused))
	}
	if b, _ := refused[0].Payload["branch"].(string); b != "client/alice" {
		t.Fatalf("refusal names branch %q, want client/alice", b)
	}
	if n := strings.Count(logs.String(), "conflicts with main"); n != 1 {
		t.Fatalf("want the refusal logged once, got %d times:\n%s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "club sync") {
		t.Fatalf("the refusal should tell the member to sync again and resolve:\n%s", logs.String())
	}
}

func TestMergerRetriesARefusedBranchOnceItsMemberSyncsAgain(t *testing.T) {
	f := newConflictFixture(t, "rfs002")
	merger := &conductor.Merger{Host: f.box, ID: sbGit.SessionIdentity("conductor", "rfs002")}
	if err := merger.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}

	if err := f.ac.Run(f.ctx, "fetch", "origin"); err != nil {
		t.Fatal(err)
	}
	if err := f.ac.Run(f.ctx, "merge", "origin/main"); err == nil {
		t.Fatal("expected alice's pull to conflict")
	}
	writeCommitPush(t, f.ctx, f.ac, f.alice, "app.txt", "main line\nalice line\n", "alice resolves", "client/alice")

	if err := merger.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := readMain(f.ctx, t, f.box, "app.txt"); got != "main line\nalice line\n" {
		t.Fatalf("alice's resolved branch should land once it moved, main has %q", got)
	}
}

func TestARefusedBranchDoesNotHoldUpACleanOne(t *testing.T) {
	f := newConflictFixture(t, "rfs003")
	bob := filepath.Join(t.TempDir(), "bob")
	if err := sbGit.Run(f.ctx, "", "clone", f.box.Bare, bob); err != nil {
		t.Fatal(err)
	}
	bc := &sbGit.Cmd{Dir: bob, Env: sbGit.SessionIdentity("bob", "rfs003").EnvVars()}
	if err := bc.Run(f.ctx, "checkout", "-B", "client/bob", "origin/main"); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, f.ctx, bc, bob, "bob.txt", "bob\n", "bob adds a file", "client/bob")

	merger := &conductor.Merger{Host: f.box, ID: sbGit.SessionIdentity("conductor", "rfs003")}
	for i := 0; i < 3; i++ {
		if err := merger.Tick(f.ctx); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}
	if got := readMain(f.ctx, t, f.box, "bob.txt"); got != "bob\n" {
		t.Fatalf("bob's clean branch should merge past alice's refused one, main has %q", got)
	}
	if got := readMain(f.ctx, t, f.box, "app.txt"); got != "main line\n" {
		t.Fatalf("main's side of alice's conflict was overwritten: %q", got)
	}
}

func TestMergerDoesNotRetryAFailedResolveUntilTheBranchMoves(t *testing.T) {
	f := newConflictFixture(t, "rfs004")
	client, events := eventRecordingControl(t)
	before := f.mainSHA(t)
	merger := &conductor.Merger{
		Host: f.box, ID: sbGit.SessionIdentity("conductor", "rfs004"), Control: client, PIN: "rfs004",
		Harness: "claude",
		Resolve: func(ctx context.Context, workDir, branch, intent string, conflicted []string) (map[string]string, error) {
			return nil, errors.New("model refused")
		},
	}
	for i := 0; i < 3; i++ {
		_ = merger.Tick(f.ctx)
	}
	if n := merger.HarnessCalls.Load(); n != 1 {
		t.Fatalf("a failed resolve was retried: %d harness calls over three ticks, want 1", n)
	}
	if got := f.mainSHA(t); got != before {
		t.Fatalf("main moved after a failed resolve")
	}
	if len(events.of(controlplane.EventMergeRefused)) != 1 {
		t.Fatalf("want one %s event after the agent failed", controlplane.EventMergeRefused)
	}
}

func TestMergerWithoutHarnessLeavesCommittedMarkersAndReportsThem(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	pin := "heal02"

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)

	seed := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	marker := "line1\n<<<<<<< HEAD\nred\n=======\nblue\n>>>>>>> origin/main\nline2\n"
	writeCommitPush(t, ctx, sc, seed, "page.txt", marker, "committed markers on main", "main")

	client, events := eventRecordingControl(t)
	logs := captureRefuseLog(t)
	merger := &conductor.Merger{Host: box, ID: sbGit.SessionIdentity("conductor", pin), Control: client, PIN: pin}
	for i := 0; i < 3; i++ {
		if err := merger.Tick(ctx); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}

	if got := readMain(ctx, t, box, "page.txt"); got != marker {
		t.Fatalf("main was rewritten with no merger agent:\n got: %q\nwant: %q", got, marker)
	}
	if n := strings.Count(logs.String(), "page.txt"); n == 0 {
		t.Fatalf("the files carrying markers should be reported:\n%s", logs.String())
	}
	if n := len(events.of(controlplane.EventMergeRefused)); n != 1 {
		t.Fatalf("want one report of the markers on main over three ticks, got %d", n)
	}
}
