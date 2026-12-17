package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/cli"
)

func TestDemoTunnelHalfBakeIsGone(t *testing.T) {
	t.Setenv("CLUB_"+"TUNNEL", "local")
	t.Setenv("CLUB_"+"PUBLIC_URL", "https://attacker.example")
	t.Setenv("CLUB_"+"DEMO_LOCAL", "http://127.0.0.1:9")
	t.Setenv("CLUB_"+"DEMO_ONCE", "1")

	var out, errb bytes.Buffer
	code := cli.Run([]string{"demo", "--public"}, &out, &errb)
	if code == 0 {
		t.Fatalf("demo --public must not succeed; out=%q err=%q", out.String(), errb.String())
	}
	combined := out.String() + errb.String()
	if strings.Contains(combined, "public demo:") {
		t.Fatalf("demo still opened a public tunnel:\n%s", combined)
	}

	root := repoRoot(t)
	if _, err := os.Stat(filepath.Join(root, "internal/demotunnel")); !os.IsNotExist(err) {
		t.Fatalf("internal/demotunnel must be deleted; stat: %v", err)
	}

	for _, rel := range []string{"AGENTS.md", "README.md"} {
		body, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		text := string(body)
		for _, needle := range []string{"Demo tunnel", "CLUB_" + "TUNNEL" + "="} {
			if strings.Contains(text, needle) {
				t.Errorf("%s still lists tunnel selector as a live backend (%q)", rel, needle)
			}
		}
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}
