package conductor

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/logx"
)

// CLUB_SRT_PRINT=<file> writes the conductor's real srt command for claude,
// one argument per line, up to (not including) the command srt runs. Used by
// the docs/macos-srt/ scripts to run commands under exactly these settings.
func TestPrintTheConductorsSrtCommand(t *testing.T) {
	out := os.Getenv("CLUB_SRT_PRINT")
	if out == "" {
		t.Skip("set CLUB_SRT_PRINT=<file>, CLUB_SRT_PRINT_HOME=<club home> and CLUB_SRT_PRINT_DIR=<run dir> to print the conductor's srt command")
	}
	clubHome, dir := os.Getenv("CLUB_SRT_PRINT_HOME"), os.Getenv("CLUB_SRT_PRINT_DIR")
	if clubHome == "" || dir == "" {
		t.Fatal("CLUB_SRT_PRINT_HOME and CLUB_SRT_PRINT_DIR must both be set")
	}
	if home, _ := os.UserHomeDir(); filepath.Clean(clubHome) == filepath.Join(home, ".club") {
		t.Fatal("CLUB_SRT_PRINT_HOME must be a throwaway club home, not ~/.club")
	}
	t.Setenv("CLUB_HOME", clubHome)
	defer SetSandboxGOOS(runtime.GOOS)()
	sandboxNotes.reset()
	var said []string
	defer logx.AddSink(func(_ time.Time, level, component, message string) {
		said = append(said, level+" "+component+": "+message)
	})()

	const marker = "__CLUB_SRT_PRINT_COMMAND__"
	bin, args := inSandbox(harness.Claude, marker, nil, dir, false)
	if bin == marker || len(args) == 0 || args[len(args)-1] != marker {
		if len(said) == 0 {
			said = []string{"nothing: no srt in " + clubHome + "/tools or on PATH, or CLUB_SANDBOX=off"}
		}
		t.Fatalf("the conductor would not wrap claude in srt here. It said:\n%s", strings.Join(said, "\n"))
	}
	lines := append([]string{bin}, args[:len(args)-1]...)
	if err := os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("settings: %s", args[1])
	t.Logf("wrote %d arguments to %s", len(lines), out)
}
