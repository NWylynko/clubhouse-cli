package cli_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestTelemetryVerbReportsOffAndRoundTrips(t *testing.T) {
	bin := buildClub(t)
	home := t.TempDir()

	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "CLUB_HOME="+home, "CLUB_TELEMETRY=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("club %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}

	if got := run("telemetry", "status"); !strings.Contains(got, "off") {
		t.Fatalf("a fresh machine reports %q, want off", strings.TrimSpace(got))
	}
	if _, err := os.Stat(filepath.Join(home, "defaults.json")); err == nil {
		t.Fatal("`status` wrote a file — asking must not decide")
	}

	if got := run("telemetry", "on"); !strings.Contains(got, "on") {
		t.Fatalf("`on` reported %q", strings.TrimSpace(got))
	}
	if got := run("telemetry", "status"); !strings.Contains(got, "on") {
		t.Fatalf("after `on`, status = %q", strings.TrimSpace(got))
	}
	raw, err := os.ReadFile(filepath.Join(home, "defaults.json"))
	if err != nil {
		t.Fatalf("defaults.json: %v", err)
	}
	if !strings.Contains(string(raw), `"telemetry": "on"`) {
		t.Fatalf("defaults.json does not carry the decision:\n%s", raw)
	}

	if got := run("telemetry", "off"); !strings.Contains(got, "off") {
		t.Fatalf("`off` reported %q", strings.TrimSpace(got))
	}
	if got := run("telemetry", "status"); !strings.Contains(got, "off") {
		t.Fatalf("after `off`, status = %q", strings.TrimSpace(got))
	}
}

func TestABoxReportsWhatItWasProvisionedWith(t *testing.T) {
	bin := buildClub(t)
	for _, tc := range []struct{ env, want string }{
		{"on", "on"},
		{"off", "off"},
	} {
		cmd := exec.Command(bin, "telemetry", "status")
		cmd.Env = append(os.Environ(), "CLUB_HOME="+t.TempDir(), "CLUB_TELEMETRY="+tc.env)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("status: %v\n%s", err, out)
		}
		if !strings.HasPrefix(strings.TrimSpace(string(out)), tc.want) {
			t.Fatalf("a box provisioned %s reports %q", tc.env, strings.TrimSpace(string(out)))
		}
	}
}

func buildClub(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "clubhouse-cli-*")
		if err != nil {
			buildErr = err
			return
		}
		bin := filepath.Join(dir, "club")
		if out, err := exec.Command("go", "build", "-o", bin, "github.com/nwylynko/clubhouse-cli/cmd/club").CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("build club: %w\n%s", err, out)
			return
		}
		builtBin = bin
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return builtBin
}

var (
	buildOnce sync.Once
	builtBin  string
	buildErr  error
)
