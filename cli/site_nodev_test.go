package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/session"
)

func liveWithoutDevURL(t *testing.T, pin string, files map[string]string) {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	work := session.ForPin(pin).Work
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(work, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := session.WriteLiveMarker(pin, session.LiveMarker{
		PID: os.Getpid(), Role: session.RoleClient, StartedAt: time.Now(), WorkTree: work,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestClubSiteOnAProjectWithNoDevCommandSaysSoCalmlyAndExitsZero(t *testing.T) {
	liveWithoutDevURL(t, "gdt123", map[string]string{"project.godot": "config_version=5\n"})

	code, out, errb := run("site", "--pin", "gdt123")
	if code != 0 {
		t.Fatalf("club site on a project with no dev server exited %d, want 0\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("club site printed %q on stdout, where scripts expect only a URL", out)
	}
	if !strings.Contains(errb, "this project has no dev server") || strings.Contains(errb, "dev-setup") {
		t.Errorf("club site should say the project has no dev server, without pointing at the removed club dev-setup:\n%s", errb)
	}
	if strings.Contains(out+errb, "yet") || strings.Contains(errb, "error:") {
		t.Errorf("club site reads as starting or broken for a project that never has a dev server:\n%s", errb)
	}
}

func TestClubSiteWithADeclaredDevCommandThatIsNotUpIsUnchanged(t *testing.T) {
	liveWithoutDevURL(t, "web123", map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`})

	code, out, errb := run("site", "--pin", "web123")
	if code != 1 {
		t.Fatalf("club site with a dev command that is not up exited %d, want 1\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	if !strings.Contains(errb, "session web123 has no dev server yet — nothing is serving the project. `club monitor` shows what the session is doing") {
		t.Errorf("the not-up-yet message changed:\n%s", errb)
	}
}
