package session_test

import (
	"os"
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
