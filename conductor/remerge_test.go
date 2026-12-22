package conductor_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func remoteReplica(t *testing.T, f *conflictFixture, pin string) *canonical.Host {
	t.Helper()
	url, err := f.box.StartServer()
	if err != nil {
		t.Fatal(err)
	}
	rc, err := canonical.OpenRemote(f.ctx, filepath.Join(t.TempDir(), "replica"), pin, url)
	if err != nil {
		t.Fatal(err)
	}
	return rc
}

func TestResolvedMergeIsNotMergedAgainBeforeTheReplicaCatchesUp(t *testing.T) {
	pin := "rmg001"
	f := newConflictFixture(t, pin)
	rc := remoteReplica(t, f, pin)
	client, events := eventRecordingControl(t)
	logs := captureRefuseLog(t)

	merger := &conductor.Merger{
		Host: rc, ID: sbGit.SessionIdentity("conductor", pin), Harness: "claude", Control: client, PIN: pin,
		Resolve: func(_ context.Context, _, _, _ string, conflicted []string) (map[string]string, error) {
			out := map[string]string{}
			for _, p := range conflicted {
				out[p] = "resolved line\n"
			}
			return out, nil
		},
	}
	for i := 0; i < 3; i++ {
		if err := merger.Tick(f.ctx); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}

	got := logs.String()
	if n := strings.Count(got, "claude resolved 1 file(s) on client/alice"); n != 1 {
		t.Errorf("want one resolved line, got %d:\n%s", n, got)
	}
	if strings.Contains(got, "clean, no AI needed") {
		t.Errorf("a branch the harness resolved was reported as a clean merge:\n%s", got)
	}
	applied := events.of(controlplane.EventMergeApplied)
	if n := len(applied); n != 1 {
		t.Fatalf("want one merge.applied event, got %d", n)
	}
	if got, want := applied[0].Payload["sha"], f.mainSHA(t); got != want {
		t.Errorf("merge.applied carries sha %v, want the merge commit %s", got, want)
	}
	if n := merger.HarnessCalls.Load(); n != 1 {
		t.Errorf("want one harness call, got %d", n)
	}
}

func TestCleanMergeIsReportedOnceBeforeTheReplicaCatchesUp(t *testing.T) {
	pin := "rmg002"
	f := newConflictFixture(t, pin)
	if err := f.ac.Run(f.ctx, "fetch", "origin"); err != nil {
		t.Fatal(err)
	}
	if err := f.ac.Run(f.ctx, "checkout", "-B", "client/bob", "origin/main"); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, f.ctx, f.ac, f.alice, "bob.txt", "bob\n", "bob adds", "client/bob")
	if err := sbGit.Run(f.ctx, f.box.Bare, "branch", "-D", "client/alice"); err != nil {
		t.Fatal(err)
	}
	rc := remoteReplica(t, f, pin)
	client, events := eventRecordingControl(t)
	logs := captureRefuseLog(t)

	merger := &conductor.Merger{Host: rc, ID: sbGit.SessionIdentity("conductor", pin), Control: client, PIN: pin}
	for i := 0; i < 3; i++ {
		if err := merger.Tick(f.ctx); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}

	if n := strings.Count(logs.String(), "merged client/bob into main (clean, no AI needed)"); n != 1 {
		t.Errorf("want one clean-merge line, got %d:\n%s", n, logs.String())
	}
	applied := events.of(controlplane.EventMergeApplied)
	if n := len(applied); n != 1 {
		t.Fatalf("want one merge.applied event, got %d", n)
	}
	if got, want := applied[0].Payload["sha"], f.mainSHA(t); got != want {
		t.Errorf("merge.applied carries sha %v, want the merge commit %s", got, want)
	}
}
