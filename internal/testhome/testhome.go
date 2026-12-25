package testhome

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Main runs a package's tests under a throwaway CLUB_HOME. It fails the run if
// the real ~/.club/sessions changed while they ran, or if a test tried to
// contact the live site. Call it from TestMain.
func Main(m *testing.M) {
	os.Exit(Run(m))
}

const markerEnv = "CLUB_TESTHOME"

// Run is Main for a TestMain that has its own teardown: it returns the exit code.
func Run(m *testing.M) int {
	if os.Getenv(markerEnv) != "" {
		return m.Run()
	}
	real := RealSessionsDir()
	before := snapshot(real)

	dir, err := os.MkdirTemp("", "clubhome-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "testhome:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for k, v := range map[string]string{"CLUB_HOME": dir, markerEnv: dir, "CLUB_SANDBOX": "off"} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "testhome:", err)
			return 1
		}
	}

	guard, err := startLiveSiteGuard()
	if err == nil {
		err = guard.setenv()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "testhome:", err)
		return 1
	}

	code := m.Run()

	if refused := guard.stop(); refused != "" {
		fmt.Fprintf(os.Stderr, "\ntesthome: these tests tried to contact the live site, and were refused:\n%s\n"+
			"Point the test at a local server instead, for example by setting update.SiteURL.\n", refused)
		if code == 0 {
			code = 1
		}
	}
	if after := snapshot(real); after != before {
		fmt.Fprintf(os.Stderr, "\ntesthome: the real %s changed while these tests ran:\n  before: %s\n  after:  %s\n"+
			"A test (here, or in a package running at the same time) resolved CLUB_HOME to the real home.\n"+
			"Every test package runs under testhome.Main; a test must not clear or override CLUB_HOME with a path outside a temp dir.\n",
			real, before, after)
		if code == 0 {
			code = 1
		}
	}
	return code
}

func RealSessionsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".club", "sessions")
}

func snapshot(dir string) string {
	if dir == "" {
		return "no home directory"
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "absent"
	}
	entries, _ := os.ReadDir(dir)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return fmt.Sprintf("mtime %s, entries [%s]", info.ModTime().Format(time.RFC3339Nano), strings.Join(names, " "))
}
