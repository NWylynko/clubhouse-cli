package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/session"
)

func savedSessionWithWorkTree(t *testing.T, pin string, files map[string]string) {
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
	if err := (session.Session{PIN: pin, Role: session.RoleClient, Branch: "client/alice"}).Save(); err != nil {
		t.Fatal(err)
	}
}

func TestDevSetupGivesNoPortAdviceWhenTheProjectHasNoDevCommand(t *testing.T) {
	savedSessionWithWorkTree(t, "gds123", map[string]string{"project.godot": "config_version=5\n"})

	code, out, errb := run("dev-setup", "--pin", "gds123")
	if code != 0 {
		t.Fatalf("club dev-setup exited %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	for _, never := range []string{"port 3000", "localhost", "PORT"} {
		if strings.Contains(out, never) {
			t.Errorf("club dev-setup with no dev command still talks about %q:\n%s", never, out)
		}
	}
	if !strings.Contains(out, "no dev server") {
		t.Errorf("club dev-setup with no dev command should say the project has no dev server:\n%s", out)
	}
}

func TestDevSetupStillGivesPortAdviceWhenThereIsADevCommand(t *testing.T) {
	savedSessionWithWorkTree(t, "wds123", map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`})

	code, out, errb := run("dev-setup", "--pin", "wds123")
	if code != 0 {
		t.Fatalf("club dev-setup exited %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	for _, want := range []string{
		"  dev        npm run dev   (detected from this work tree)",
		"Run them in the work tree. Your branch uses the standard port 3000:\nthe dev command reads PORT and defaults to 3000, so http://localhost:3000 is yours.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("club dev-setup with a dev command lost %q:\n%s", want, out)
		}
	}
}

func TestDevSetupHelpDoesNotPromisePort3000ToEveryProject(t *testing.T) {
	code, out, _ := run("dev-setup", "--help")
	if code != 0 {
		t.Fatalf("club dev-setup --help exited %d", code)
	}
	if strings.Contains(out, "synced yet, on the standard port 3000.") {
		t.Errorf("the help promises port 3000 to every project:\n%s", out)
	}
	if !strings.Contains(out, "no dev command") {
		t.Errorf("the help does not say what happens for a project with no dev command:\n%s", out)
	}
}
