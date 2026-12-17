package controlplane_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/netbind"
)

func TestNoEnvResolvesToLoopback(t *testing.T) {
	t.Setenv("CLUB_CONTROL", "")

	const want = "http://127.0.0.1:7777"
	if got := controlplane.BaseURL(""); got != want {
		t.Fatalf("BaseURL with no env = %q, want %q", got, want)
	}
	if got := netbind.BindForControl(controlplane.BaseURL("")); got != "" {
		t.Fatalf("loopback default must keep BindForControl on loopback (\"\"), got %q", got)
	}
}

func TestBaseURLPrefersOverrideThenEnvThenDefault(t *testing.T) {
	t.Setenv("CLUB_CONTROL", "http://from-env:7777")

	if got := controlplane.BaseURL("http://from-flag:7777/"); got != "http://from-flag:7777" {
		t.Fatalf("--control override lost: %q", got)
	}
	if got := controlplane.BaseURL(""); got != "http://from-env:7777" {
		t.Fatalf("CLUB_CONTROL ignored: %q", got)
	}

	t.Setenv("CLUB_CONTROL", "")
	if got := controlplane.BaseURL(""); got != controlplane.DefaultURL {
		t.Fatalf("empty env should fall through to DefaultURL: %q", got)
	}
}

func TestALinkTimeStampOverridesTheDefault(t *testing.T) {
	t.Setenv("CLUB_CONTROL", "")
	prev := controlplane.DefaultURL
	controlplane.DefaultURL = "https://stamped.example"
	t.Cleanup(func() { controlplane.DefaultURL = prev })

	if got := controlplane.BaseURL(""); got != "https://stamped.example" {
		t.Fatalf("stamped DefaultURL ignored: %q", got)
	}
	if got := controlplane.BaseURL("http://from-flag:7777"); got != "http://from-flag:7777" {
		t.Fatalf("flag must still beat a stamp: %q", got)
	}
	t.Setenv("CLUB_CONTROL", "http://from-env:7777")
	if got := controlplane.BaseURL(""); got != "http://from-env:7777" {
		t.Fatalf("env must still beat a stamp: %q", got)
	}
}

func TestDeprecatedRendezvousAliasIsGone(t *testing.T) {
	t.Setenv("CLUB_CONTROL", "")
	t.Setenv("CLUB_"+"RENDEZVOUS", "http://deprecated:7777")

	if got := controlplane.BaseURL(""); got == "http://deprecated:7777" {
		t.Fatalf("deprecated rendezvous alias still resolves: %q", got)
	}
	if got := controlplane.BaseURL(""); got != "http://127.0.0.1:7777" {
		t.Fatalf("got %q, want loopback default", got)
	}
}

func TestReleasePathStampsDefaultURLFromCONTROL_URL(t *testing.T) {
	root := repoRoot(t)
	out := filepath.Join(t.TempDir(), "clubhouse-stamp-check")
	stamp := "https://ci-stamped.example"
	cmd := exec.Command("make", "-C", root, "build", "HOSTBIN="+out, "CONTROL_URL="+stamp)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make build with CONTROL_URL: %v\n%s", err, b)
	}
	bin, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bin), stamp) {
		t.Fatalf("stamped URL %q not present in binary built with CONTROL_URL", stamp)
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
