package session_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/session"
)

func TestAStandingUpSessionIsLiveButNotReady(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	st, err := session.BeginStandup("bootup", session.RoleClient, "client/alice")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Release()

	m, live := session.LiveHere("bootup")
	if !live {
		t.Fatal("a session being stood up on this machine did not report as live")
	}
	if !m.ReadyAt.IsZero() {
		t.Fatal("a session whose work tree does not exist yet reported ready")
	}
	if !session.StandingUp("bootup") {
		t.Fatal("StandingUp said no while the standup lock was held")
	}
	if _, up := session.ReadyHere("bootup"); up {
		t.Fatal("ReadyHere said yes before the work tree was built")
	}
	if pins, err := session.LivePins(); err != nil || len(pins) != 1 {
		t.Fatalf("LivePins = %v (err %v), want the session being stood up", pins, err)
	}
}

func TestReadyWakesAWaiterAndTheSessionOpens(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	st, err := session.BeginStandup("wakeup", session.RoleClient, "client/alice")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Release()

	waited := make(chan error, 1)
	go func() { waited <- session.WaitUntilReady(context.Background(), "wakeup") }()

	if err := st.Ready(session.Session{PIN: "wakeup", Role: session.RoleClient, Branch: "client/alice"}, session.ForPin("wakeup").Work); err != nil {
		t.Fatal(err)
	}
	if err := <-waited; err != nil {
		t.Fatalf("a waiter did not wake cleanly on Ready: %v", err)
	}
	if session.StandingUp("wakeup") {
		t.Fatal("still standing up after Ready")
	}
	m, up := session.ReadyHere("wakeup")
	if !up {
		t.Fatal("ReadyHere said no after Ready")
	}
	if m.Branch != "alice" {
		t.Fatalf("branch label = %q, want alice", m.Branch)
	}
	if err := session.WaitUntilReady(context.Background(), "wakeup"); err != nil {
		t.Fatalf("waiting on an already-ready session: %v", err)
	}
}

func TestAnAbandonedStandupWakesWaitersWithAnError(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	st, err := session.BeginStandup("abndn1", session.RoleClient, "client/alice")
	if err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- session.WaitUntilReady(context.Background(), "abndn1") }()

	st.Release()

	err = <-waited
	if err == nil {
		t.Fatal("a waiter reported success after the standup was abandoned")
	}
	if !strings.Contains(err.Error(), "stopped standing up") {
		t.Fatalf("error did not name what happened: %v", err)
	}
	if _, live := session.LiveHere("abndn1"); live {
		t.Fatal("an abandoned standup left a live marker on disk")
	}
}

func TestAMarkerFromBeforeReadyAtStillOpens(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLUB_HOME", home)
	const pin = "oldbin"
	if err := session.WriteLiveMarker(pin, session.LiveMarker{
		PID: os.Getpid(), Role: session.RoleClient, Branch: "alice", StartedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(session.ForPin(pin).Work, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if session.StandingUp(pin) {
		t.Fatal("a session from an older build was mistaken for one still standing up")
	}
	if _, up := session.ReadyHere(pin); !up {
		t.Fatal("ReadyHere refused a session whose work tree is on disk")
	}
	if err := session.WaitUntilReady(context.Background(), pin); err != nil {
		t.Fatalf("waiting on an older build's live session: %v", err)
	}
}

func TestWaitingForAWorkTreeHonoursCancellation(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	st, err := session.BeginStandup("cancl1", session.RoleClient, "client/alice")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := session.WaitUntilReady(ctx, "cancl1"); err == nil {
		t.Fatal("a cancelled wait reported the work tree ready")
	}
}
