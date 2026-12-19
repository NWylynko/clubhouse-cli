package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/cli"
	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestAWordThatIsNeitherACommandNorAPINSaysHowToJoin(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	for _, word := range []string{"notacommand", "abc12", "ABC123", "abc-12"} {
		var out, errb bytes.Buffer
		code := cli.Run([]string{word}, &out, &errb)
		if code == 0 {
			t.Errorf("club %s exited 0, want non-zero\nout=%q err=%q", word, out.String(), errb.String())
		}
		if !strings.Contains(errb.String(), `unknown command "`+word+`"`) {
			t.Errorf("club %s stderr = %q, want the unknown command error", word, errb.String())
		}
		if !strings.Contains(errb.String(), "to join a session: club join <pin>") {
			t.Errorf("club %s stderr = %q, want the hint on how to join", word, errb.String())
		}
	}
}

func TestARealSubcommandWinsOverAPINShapedWord(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	if err := controlplane.ValidatePIN("status"); err != nil {
		t.Fatalf("status is no longer PIN-shaped (%v), so this test proves nothing", err)
	}
	var out, errb bytes.Buffer
	if code := cli.Run([]string{"status"}, &out, &errb); code != 0 {
		t.Fatalf("club status exit code = %d\nout=%q err=%q", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "no session on this machine") {
		t.Fatalf("club status did not run status: out=%q err=%q", out.String(), errb.String())
	}
}

func TestEveryPINShapedRootCommandIsReservedSoNoSessionIsMintedWithItsName(t *testing.T) {
	root := cli.NewRootCmd()
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	var shaped int
	for _, c := range root.Commands() {
		for _, name := range append([]string{c.Name()}, c.Aliases...) {
			if controlplane.ValidatePIN(name) != nil {
				continue
			}
			shaped++
			if !controlplane.IsReservedPIN(name) {
				t.Errorf("`club %s` is a command and a valid PIN, so `club %s` could never join a session minted as %q: add it to the reserved PINs in controlplane", name, name, name)
			}
		}
	}
	if shaped == 0 {
		t.Fatal("no root command is PIN-shaped, so the walk found nothing to check")
	}
}

func TestTheSitesTopLevelPagesAreReservedPINs(t *testing.T) {
	for _, route := range []string{"device", "guides"} {
		if !controlplane.IsReservedPIN(route) {
			t.Errorf("clubhouse.sh/%s is a page on the site, so a session minted as %q could not be joined with curl: reserve it", route, route)
		}
	}
}
