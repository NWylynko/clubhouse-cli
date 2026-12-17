package firstrun_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/firstrun"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

func TestSavingWizardDefaultsKeepsTheTelemetryDecision(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLUB_HOME", dir)
	if err := os.Unsetenv(telemetry.EnvMode); err != nil {
		t.Fatal(err)
	}
	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	if err := firstrun.SaveDefaults(firstrun.Plan{Brief: "a chess app"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "defaults.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"telemetry": "on"`) {
		t.Fatalf("the wizard clobbered this machine's telemetry decision:\n%s", raw)
	}
	if on, _ := telemetry.Resolve(); !on {
		t.Fatal("resolve says off after the wizard saved its pre-fills")
	}
	if !strings.Contains(string(raw), "a chess app") {
		t.Fatalf("the wizard's brief was lost:\n%s", raw)
	}
}
