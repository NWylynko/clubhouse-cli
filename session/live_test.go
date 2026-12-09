package session_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/session"
)

func TestAReaderNeverSeesTheLiveMarkerMissingWhileItIsRewritten(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	const pin = "rewrit"
	m := session.LiveMarker{PID: os.Getpid(), Role: session.RoleClient, Branch: "alice", StartedAt: time.Now().UTC()}
	if err := session.WriteLiveMarker(pin, m); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		for range 300 {
			m.ReadyAt = time.Now().UTC()
			if err := session.WriteLiveMarker(pin, m); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()

	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
		if _, live := session.LiveHere(pin); !live {
			<-done
			t.Fatal("a session being rewritten read as not live — a reader caught the marker half-written and deleted it")
		}
	}
}

func TestLiveJSONSaysWaitingWithNoReadyAtThenAdmittedWithTheWorkTree(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	const pin = "stat12"
	s, err := session.BeginStandup(pin, session.RoleClient, "client/alice")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Release()
	raw, err := os.ReadFile(session.ForPin(pin).Live())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"state": "waiting"`) || strings.Contains(string(raw), "readyAt") {
		t.Fatalf("live.json while knocking = %s, want state waiting and no readyAt", raw)
	}
	if st := session.StatusOf(pin); st.State != session.StateWaiting {
		t.Fatalf("status while knocking = %q, want waiting", st.State)
	}
	work := session.ForPin(pin).Work
	if err := s.Ready(session.Session{PIN: pin, Role: session.RoleClient, Branch: "client/alice"}, work); err != nil {
		t.Fatal(err)
	}
	m, ok := session.LiveHere(pin)
	if !ok || m.State != session.StateAdmitted || m.WorkTree != work || m.ReadyAt.IsZero() {
		t.Fatalf("live.json once ready = %+v, want admitted, workTree %s and a readyAt", m, work)
	}
	if st := session.StatusOf(pin); st.State != session.StateAdmitted || st.WorkTree != work {
		t.Fatalf("status once ready = %+v, want admitted at %s", st, work)
	}
}

func TestStatusIsNotAdmittedJustBecauseTheCloneHasStarted(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	const pin = "clon12"
	s, err := session.BeginStandup(pin, session.RoleClient, "client/alice")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Release()
	if err := os.MkdirAll(session.ForPin(pin).Work+"/.git", 0o755); err != nil {
		t.Fatal(err)
	}
	if st := session.StatusOf(pin); st.State != session.StateWaiting {
		t.Fatalf("status mid-clone = %q, want waiting until the work tree (and its AGENTS.md) is ready", st.State)
	}
}
