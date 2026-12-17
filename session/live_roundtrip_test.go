package session_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/session"
)

func TestWriteLiveAndClearRoundtrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLUB_HOME", home)

	meta := session.Session{PIN: "abc123", Role: session.RoleClient, Branch: "client/nick"}
	if err := session.WriteLive(meta); err != nil {
		t.Fatalf("WriteLive: %v", err)
	}
	livePath := filepath.Join(home, "sessions", "abc123", "live.json")
	if _, err := os.Stat(livePath); err != nil {
		t.Fatalf("live.json not written: %v", err)
	}
	entries, err := session.LivePins()
	if err != nil {
		t.Fatalf("LivePins: %v", err)
	}
	if len(entries) != 1 || entries[0].PIN != "abc123" {
		t.Fatalf("LivePins = %+v, want one entry abc123", entries)
	}
	if entries[0].Live.PID != os.Getpid() {
		t.Fatalf("pid = %d, want %d", entries[0].Live.PID, os.Getpid())
	}
	if err := session.ClearLive("abc123"); err != nil {
		t.Fatalf("ClearLive: %v", err)
	}
	entries, err = session.LivePins()
	if err != nil {
		t.Fatalf("LivePins after clear: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("LivePins after clear = %+v, want empty", entries)
	}
}

func TestLivePinsDropsStaleMarker(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLUB_HOME", home)
	pin := "stale1"
	if err := os.MkdirAll(session.ForPin(pin).Root, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := session.LiveMarker{
		PID:       999999999,
		Role:      session.RoleClient,
		Branch:    "ada",
		StartedAt: time.Now().UTC(),
	}
	if err := session.WriteLiveMarker(pin, stale); err != nil {
		t.Fatalf("WriteLiveMarker: %v", err)
	}
	entries, err := session.LivePins()
	if err != nil {
		t.Fatalf("LivePins: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("stale marker not removed, LivePins = %+v", entries)
	}
	if _, err := os.Stat(session.ForPin(pin).Live()); err == nil {
		t.Fatal("stale live.json should have been deleted")
	}
}

func TestLivePinsSortsMostRecentFirst(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLUB_HOME", home)
	older := time.Now().UTC().Add(-time.Hour)
	newer := time.Now().UTC()
	for _, tc := range []struct {
		pin string
		at  time.Time
	}{
		{"older1", older},
		{"newer1", newer},
	} {
		if err := os.MkdirAll(session.ForPin(tc.pin).Root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := session.WriteLiveMarker(tc.pin, session.LiveMarker{
			PID: os.Getpid(), Role: session.RoleClient, StartedAt: tc.at,
		}); err != nil {
			t.Fatalf("WriteLiveMarker %s: %v", tc.pin, err)
		}
	}
	entries, err := session.LivePins()
	if err != nil {
		t.Fatalf("LivePins: %v", err)
	}
	if len(entries) != 2 || entries[0].PIN != "newer1" || entries[1].PIN != "older1" {
		t.Fatalf("sort order = %+v, want newer1 then older1", entries)
	}
}
