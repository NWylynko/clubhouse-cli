package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/contracts"
)

const runRemovedMessage = "`club run` was removed. To run a command in your own work tree, `club open` and run it there. To run it on the session's box, use `club box run <cmd>`."

func TestClubRunIsRemovedAndSaysWhereToGoInstead(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	for _, args := range [][]string{
		{"run"},
		{"run", "echo", "hello"},
		{"run", "dev"},
		{"run", "--", "npm", "run", "migrate"},
		{"run", "--pin", "abc123", "echo", "hello"},
		{"run", "--help"},
	} {
		var out, errb bytes.Buffer
		code := Run(args, &out, &errb)
		if code == 0 {
			t.Errorf("club %s exited 0, want non-zero\nout=%q err=%q", strings.Join(args, " "), out.String(), errb.String())
		}
		if !strings.Contains(errb.String(), runRemovedMessage) {
			t.Errorf("club %s stderr = %q, want it to contain %q", strings.Join(args, " "), errb.String(), runRemovedMessage)
		}
		if strings.Contains(out.String(), "hello") {
			t.Errorf("club %s still ran the command: %q", strings.Join(args, " "), out.String())
		}
	}
}

func TestHelpNoLongerListsClubRun(t *testing.T) {
	var out bytes.Buffer
	if code := Run([]string{"--help"}, &out, &out); code != 0 {
		t.Fatalf("--help exit code = %d\n%s", code, out.String())
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "run ") {
			t.Errorf("help still lists `run`: %q", line)
		}
	}
}

func TestTheSessionContractNoLongerRecommendsClubRun(t *testing.T) {
	work := t.TempDir()
	if err := contracts.Install(work, "abc123"); err != nil {
		t.Fatal(err)
	}
	for _, f := range contracts.Files {
		b, err := os.ReadFile(filepath.Join(work, f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "club run") {
			t.Errorf("%s installed into a session still mentions `club run`", f)
		}
	}
}
