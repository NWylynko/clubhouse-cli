package cli

import (
	"strings"
	"testing"
)

const devSetupRemovedMessage = "`club dev-setup` was removed. Use `club dev`: it installs and starts your branch's dev server in the sandbox, and prints its URL."

func TestClubDevSetupIsRemovedAndPointsAtClubDev(t *testing.T) {
	savedSessionWithWorkTree(t, "dsp123", map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`})
	for _, args := range [][]string{
		{"dev-setup"},
		{"dev-setup", "--pin", "dsp123"},
		{"dev-setup", "--help"},
	} {
		code, out, errb := run(args...)
		if code == 0 {
			t.Errorf("club %s exited 0, want non-zero\nout=%q err=%q", strings.Join(args, " "), out, errb)
		}
		if !strings.Contains(errb, devSetupRemovedMessage) {
			t.Errorf("club %s stderr = %q, want it to contain %q", strings.Join(args, " "), errb, devSetupRemovedMessage)
		}
	}
}

func TestHelpListsClubDevAndNotDevSetup(t *testing.T) {
	_, help, _ := run("--help")
	if strings.Contains(help, "dev-setup") || !strings.Contains(help, "  dev ") {
		t.Errorf("help should list dev and not dev-setup:\n%s", help)
	}
}
