package syncengine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func TestASyncThatMeetsAPausedHostWaitsAndThenSucceeds(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	srv := &gitserver.Server{Bare: seedMain(t, ctx, root)}
	srv.AllowPause(func(context.Context) bool { return true })
	url, err := srv.Start("main.git")
	mustS(t, err)
	defer srv.Close(ctx)

	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "pull01")
	mustS(t, syncengine.CloneClient(ctx, url, work, "client/agent", id))
	mustS(t, os.WriteFile(filepath.Join(work, "new.txt"), []byte("new\n"), 0o644))

	token, err := gitserver.PauseWrites(ctx, url)
	mustS(t, err)
	notServed := syncengine.WhileServed(func(context.Context) bool { return false })
	if _, err := syncengine.Sync(ctx, work, "client/agent", "origin", "", "add new", id, notServed); err == nil {
		t.Fatal("the paused host took the push, so this proves nothing")
	}

	asked := make(chan struct{}, 200)
	go func() {
		<-asked
		<-asked
		_ = gitserver.ResumeWrites(ctx, url, token)
	}()
	served := syncengine.WhileServed(func(context.Context) bool { asked <- struct{}{}; return true })
	if _, err := syncengine.Sync(ctx, work, "client/agent", "origin", "", "add new", id, served); err != nil {
		t.Fatalf("a sync during a pause failed instead of waiting: %v", err)
	}
	if err := sbGit.Run(ctx, srv.Bare, "cat-file", "-e", "client/agent:new.txt"); err != nil {
		t.Fatalf("the sync said ok but its work is not on the host: %v", err)
	}
}

func TestARejectedPushIsNotRetried(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	bare := seedMain(t, ctx, root)
	id := sbGit.SessionIdentity("agent", "pull01")
	one, two := filepath.Join(root, "one"), filepath.Join(root, "two")
	mustS(t, syncengine.CloneClient(ctx, bare, one, "client/agent", id))
	mustS(t, syncengine.CloneClient(ctx, bare, two, "client/agent", id))
	mustS(t, os.WriteFile(filepath.Join(one, "a.txt"), []byte("a\n"), 0o644))
	mustS(t, syncengine.Push(ctx, one, "client/agent", "origin", "a", id))
	mustS(t, os.WriteFile(filepath.Join(two, "b.txt"), []byte("b\n"), 0o644))

	began := time.Now()
	err := syncengine.Push(ctx, two, "client/agent", "origin", "b", id,
		syncengine.WhileServed(func(context.Context) bool { return true }))
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("want a rejection, got %v", err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Fatalf("a rejection was retried for %s", took)
	}
}
