package gitserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

type pausable struct {
	*Server
	t     *testing.T
	url   string
	work  string
	holds atomic.Bool
}

func startPausable(t *testing.T) *pausable {
	t.Helper()
	gittest.RequireBin(t)
	ctx := context.Background()
	dir := t.TempDir()
	p := &pausable{Server: &Server{Bare: filepath.Join(dir, "bare.git")}, t: t, work: filepath.Join(dir, "work")}
	p.holds.Store(true)
	p.AllowPause(func(context.Context) bool { return p.holds.Load() })
	if err := sbGit.Run(ctx, "", "init", "-q", "--bare", "-b", "main", p.Bare); err != nil {
		t.Fatal(err)
	}
	u, err := p.Start("main.git")
	if err != nil {
		t.Fatal(err)
	}
	p.url = u
	t.Cleanup(func() { _ = p.Close(ctx) })
	if err := sbGit.Run(ctx, "", "clone", "-q", u, p.work); err != nil {
		t.Fatal(err)
	}
	if err := p.push(); err != nil {
		t.Fatalf("push before any pause: %v", err)
	}
	return p
}

func (p *pausable) push() error {
	p.t.Helper()
	c := &sbGit.Cmd{Dir: p.work, Env: sbGit.SessionIdentity("t", "pause1").EnvVars()}
	if err := c.Run(context.Background(), "commit", "-q", "--allow-empty", "-m", "x"); err != nil {
		p.t.Fatal(err)
	}
	return c.Run(context.Background(), "push", "-q", "origin", "HEAD:refs/heads/main")
}

func shortenPause(t *testing.T, first, again time.Duration) {
	t.Helper()
	wasFor, wasEvery := pauseFor, stillEvery
	pauseFor, stillEvery = first, again
	t.Cleanup(func() { pauseFor, stillEvery = wasFor, wasEvery })
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func TestAPauseRefusesEveryWriteButStillServesReads(t *testing.T) {
	p := startPausable(t)
	ctx := context.Background()
	token, err := PauseWrites(ctx, p.url)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.push(); err == nil {
		t.Fatal("a push landed during the pause")
	}
	if _, ok := p.BeginWrite(); ok {
		t.Fatal("a direct write to the bare repo was let through during the pause")
	}
	if err := sbGit.Run(ctx, "", "ls-remote", p.url); err != nil {
		t.Fatalf("reads stopped during the pause: %v", err)
	}
	if err := ResumeWrites(ctx, p.url, "someone-elses-token"); err == nil {
		t.Fatal("a caller without the token ended the pause")
	}
	if _, err := PauseWrites(ctx, p.url); err == nil || errors.Is(err, ErrCannotPause) {
		t.Fatalf("a second takeover got its own pause over the first: %v", err)
	}
	if err := ResumeWrites(ctx, p.url, token); err != nil {
		t.Fatal(err)
	}
	if err := p.push(); err != nil {
		t.Fatalf("push after the pause ended: %v", err)
	}
}

func TestAPauseWaitsForTheWriteInProgress(t *testing.T) {
	p := startPausable(t)
	end, ok := p.BeginWrite()
	if !ok {
		t.Fatal("no write allowed before the pause")
	}
	paused := make(chan error, 1)
	go func() {
		_, err := PauseWrites(context.Background(), p.url)
		paused <- err
	}()
	select {
	case err := <-paused:
		t.Fatalf("paused while a write was still in progress (err %v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	end()
	if err := <-paused; err != nil {
		t.Fatal(err)
	}
}

func TestAnAbandonedPauseEndsOnlyOnceThisHostIsKnownToStillHoldGit(t *testing.T) {
	shortenPause(t, 100*time.Millisecond, 50*time.Millisecond)
	p := startPausable(t)
	p.holds.Store(false)
	if _, err := PauseWrites(context.Background(), p.url); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if err := p.push(); err == nil {
		t.Fatal("the pause ended while the control plane did not say this host still holds git")
	}
	p.holds.Store(true)
	eventually(t, "writes resume", func() bool { return p.push() == nil })
}

func TestTheClaimWindowClosesBeforeAnAbandonedPauseEnds(t *testing.T) {
	if ClaimWithin >= PauseFor {
		t.Fatalf("a takeover may claim for %s but the host resumes after %s", ClaimWithin, PauseFor)
	}
}

func TestAClubWithoutThePauseIsReportedAsSuch(t *testing.T) {
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	if err := CanPause(context.Background(), old.URL+"/main.git"); !errors.Is(err, ErrCannotPause) {
		t.Fatalf("CanPause = %v", err)
	}
	if _, err := PauseWrites(context.Background(), old.URL+"/main.git"); !errors.Is(err, ErrCannotPause) {
		t.Fatalf("PauseWrites = %v", err)
	}
	if err := CanPause(context.Background(), startPausable(t).url); err != nil {
		t.Fatalf("CanPause on a current host = %v", err)
	}
}
