package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

func TestClubDevOnAProjectWithNoDevServerSaysHowToCheckItInstead(t *testing.T) {
	savedSessionWithWorkTree(t, "gdv123", map[string]string{"project.godot": "config_version=5\n"})
	code, out, errb := run("dev", "--pin", "gdv123")
	if code != 0 {
		t.Fatalf("club dev with no dev server exited %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	if !strings.Contains(errb, "no dev server") || !strings.Contains(errb, "the way the project runs") || strings.Contains(out, "http://") {
		t.Fatalf("club dev with no dev server should say how to check it instead:\nstdout:\n%s\nstderr:\n%s", out, errb)
	}
}

func TestClubDevTakesOnlySandboxOffAndNeverRemembersIt(t *testing.T) {
	savedSessionWithWorkTree(t, "sbx123", map[string]string{"project.godot": "config_version=5\n"})
	t.Setenv(sandbox.EnvVar, "")
	if code, _, errb := run("dev", "--pin", "sbx123", "--sandbox", "install"); code == 0 || !strings.Contains(errb, "--sandbox off") {
		t.Fatalf("club dev --sandbox install should be refused, got %d: %s", code, errb)
	}
	if code, out, errb := run("dev", "--pin", "sbx123", "--sandbox", "off"); code != 0 {
		t.Fatalf("club dev --sandbox off exited %d:\n%s%s", code, out, errb)
	}
	if c := sandbox.Remembered(os.Getenv("CLUB_HOME")); c != sandbox.NoChoice {
		t.Fatalf("club dev --sandbox off was remembered for the machine: %v", c)
	}
}

func TestDevSetupIsHiddenAndPointsAtClubDev(t *testing.T) {
	_, help, _ := run("--help")
	if strings.Contains(help, "dev-setup") || !strings.Contains(help, "  dev ") {
		t.Fatalf("help should list dev and not dev-setup:\n%s", help)
	}
	savedSessionWithWorkTree(t, "dsp123", map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`})
	if _, out, _ := run("dev-setup", "--pin", "dsp123"); !strings.HasPrefix(out, "`club dev` runs this for you") {
		t.Fatalf("club dev-setup should start by pointing at club dev:\n%s", out)
	}
}
