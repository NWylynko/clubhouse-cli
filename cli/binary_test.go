package cli_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStaticBinaryRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping binary build in -short mode")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go toolchain not on PATH: %v", err)
	}

	bin := filepath.Join(t.TempDir(), "club")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}

	build := exec.Command(goBin, "build", "-o", bin, "github.com/nwylynko/clubhouse-cli/cmd/club")
	build.Env = append(build.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("static build failed: %v\n%s", err, out)
	}

	out, err := exec.Command(bin, "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("running the built binary failed: %v\n%s", err, out)
	}
	for _, v := range []string{"join", "sync"} {
		if !strings.Contains(string(out), v) {
			t.Errorf("built binary --help missing verb %q:\n%s", v, out)
		}
	}
	if strings.Contains(string(out), "\n  demo") && !strings.Contains(string(out), "Demo mode") {
		t.Errorf("built binary lists a demo verb that is not demo mode — the public-URL verb was deleted:\n%s", out)
	}
}
