package session_test

import (
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/session"
)

func TestForPinLayout(t *testing.T) {
	t.Setenv("CLUB_HOME", "/tmp/club-home")
	p := session.ForPin("4827")

	wantRoot := filepath.Join("/tmp/club-home", "sessions", "4827")
	if p.Root != wantRoot {
		t.Errorf("Root = %q, want %q", p.Root, wantRoot)
	}
	for name, sub := range map[string]string{"Main": p.Main, "Work": p.Work} {
		if filepath.Dir(sub) != p.Root {
			t.Errorf("%s (%q) is not directly under the session root %q", name, sub, p.Root)
		}
	}
}

func TestSaveLoadRoundtrip(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())

	want := session.Session{
		PIN:             "abc123",
		Role:            session.RoleClient,
		Branch:          "slop/alice",
		HostOverlayAddr: "100.64.0.1:9418",
	}
	if err := want.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := session.Load("abc123")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.PIN != want.PIN {
		t.Errorf("PIN got %q want %q", got.PIN, want.PIN)
	}
	if got.Role != want.Role {
		t.Errorf("Role got %q want %q", got.Role, want.Role)
	}
	if got.Branch != want.Branch {
		t.Errorf("Branch got %q want %q", got.Branch, want.Branch)
	}
	if got.HostOverlayAddr != want.HostOverlayAddr {
		t.Errorf("HostOverlayAddr got %q want %q", got.HostOverlayAddr, want.HostOverlayAddr)
	}
}
