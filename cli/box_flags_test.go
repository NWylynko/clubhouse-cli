package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/cli"
	"github.com/spf13/cobra"
)

func TestBoxAddDefaultsToPullingTheVersionedImage(t *testing.T) {
	add := boxAddCmd(t)
	if err := add.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	opt, err := cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if opt.BuildLocal {
		t.Fatal("default must be the pull path")
	}
	if want := "ghcr.io/nwylynko/clubhouse-box:"; !strings.HasPrefix(opt.ImageRef, want) {
		t.Fatalf("ImageRef = %q, want the published repo %q", opt.ImageRef, want)
	}
	if !strings.HasSuffix(opt.ImageRef, ":"+cli.Version) && !strings.HasSuffix(opt.ImageRef, ":latest") {
		t.Fatalf("ImageRef = %q, want this CLI's version %q (or the :latest fallback)", opt.ImageRef, cli.Version)
	}
	if opt.PullPolicy != "always" {
		t.Fatalf("PullPolicy = %q, want always", opt.PullPolicy)
	}
	if len(opt.Binary) != 0 || opt.Image != "" {
		t.Fatalf("pull path must ship no binary and build no local tag: %+v", opt)
	}
	if opt.CLIVersion != cli.Version {
		t.Fatalf("CLIVersion = %q, want %q — the drift guard needs it", opt.CLIVersion, cli.Version)
	}
	if opt.Container != "clubhouse-boxpin" {
		t.Fatalf("Container = %q", opt.Container)
	}
}

func TestBoxAddImageFlagOverridesPullRef(t *testing.T) {
	add := boxAddCmd(t)
	if err := add.ParseFlags([]string{"--image", "reg.example/box:1"}); err != nil {
		t.Fatal(err)
	}
	opt, err := cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if opt.ImageRef != "reg.example/box:1" {
		t.Fatalf("--image ignored: ImageRef = %q", opt.ImageRef)
	}
}

func TestBoxAddBuildLocalWiring(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "club-linux-amd64")
	if err := os.WriteFile(bin, []byte("ELF-ish"), 0o755); err != nil {
		t.Fatal(err)
	}

	add := boxAddCmd(t)
	if err := add.ParseFlags([]string{"--build-local", "--binary", bin}); err != nil {
		t.Fatal(err)
	}
	opt, err := cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if !opt.BuildLocal || string(opt.Binary) != "ELF-ish" {
		t.Fatalf("build-local wiring: %+v", opt)
	}
	if opt.Image != "" || opt.ImageRef != "" {
		t.Fatalf("build-local must not set a pull ref: Image=%q ImageRef=%q", opt.Image, opt.ImageRef)
	}

	add = boxAddCmd(t)
	if err := add.ParseFlags([]string{"--build-local"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.BoxAddOptions(add, "boxpin"); err == nil || !strings.Contains(err.Error(), "--binary") {
		t.Fatalf("want a --binary-required error, got %v", err)
	}
}

func TestBoxAddBinaryWithoutBuildLocalWarnsAndIsIgnored(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "club-linux-amd64")
	if err := os.WriteFile(bin, []byte("ELF-ish"), 0o755); err != nil {
		t.Fatal(err)
	}
	add := boxAddCmd(t)
	var errBuf bytes.Buffer
	add.SetErr(&errBuf)
	if err := add.ParseFlags([]string{"--binary", bin}); err != nil {
		t.Fatal(err)
	}
	opt, err := cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if len(opt.Binary) != 0 {
		t.Fatal("pull path must not ship a binary")
	}
	if !strings.Contains(errBuf.String(), "--build-local") {
		t.Fatalf("expected a warning pointing at --build-local, got %q", errBuf.String())
	}
}

func TestBoxAddUsesTheTemporaryDockerControlPlaneRouteByDefault(t *testing.T) {
	t.Setenv("CLUB_CONTROL", "http://cp.example:7799")
	t.Setenv("CLUB_BOX_CONTROL", "")
	add := boxAddCmd(t)
	if err := add.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	opt, err := cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if opt.ControlURL != "http://cp.example:7799" {
		t.Fatalf("container CLUB_CONTROL = %q, want the one this CLI uses", opt.ControlURL)
	}
	if opt.Control == nil || opt.Control.Base != opt.ControlURL {
		t.Fatalf("the CLI must poll the same control plane it hands the box: %+v", opt.Control)
	}
	if opt.ContainerControlURL != "http://clubhouse-control-plane:7777" {
		t.Fatalf("container control route = %q", opt.ContainerControlURL)
	}
}

func TestBoxAddCanGiveTheContainerAnInternalControlPlaneRoute(t *testing.T) {
	t.Setenv("CLUB_CONTROL", "http://remote-box:7777")
	t.Setenv("CLUB_BOX_CONTROL", "http://clubhouse-control-plane:7777")
	add := boxAddCmd(t)
	if err := add.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	opt, err := cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if opt.Control == nil || opt.Control.Base != "http://remote-box:7777" {
		t.Fatalf("public control route changed: %+v", opt.Control)
	}
	if opt.ContainerControlURL != "http://clubhouse-control-plane:7777" {
		t.Fatalf("container control route = %q", opt.ContainerControlURL)
	}
}

func TestBoxAddPullPolicyAndRequireMatchWiring(t *testing.T) {
	add := boxAddCmd(t)
	if err := add.ParseFlags([]string{"--pull", "missing", "--require-version-match"}); err != nil {
		t.Fatal(err)
	}
	opt, err := cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if opt.PullPolicy != "missing" || !opt.RequireVersionMatch {
		t.Fatalf("flags not wired: %+v", opt)
	}
}

func TestBoxAddTakesOverByDefaultAndNotUnderNoCutover(t *testing.T) {
	add := boxAddCmd(t)
	if err := add.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	opt, err := cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if !opt.Takeover {
		t.Fatal("box add must take the host role by default — otherwise the box boots as a passive client and --dev never runs")
	}

	add = boxAddCmd(t)
	if err := add.ParseFlags([]string{"--no-cutover"}); err != nil {
		t.Fatal(err)
	}
	opt, err = cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if opt.Takeover {
		t.Fatal("--no-cutover means hosting does not move; it must not take over either")
	}
}

func TestBoxAddNoCutoverWithDevWarnsTheDevCommandWillNotRun(t *testing.T) {
	add := boxAddCmd(t)
	var errBuf bytes.Buffer
	add.SetErr(&errBuf)
	if err := add.ParseFlags([]string{"--no-cutover", "--dev", "npm run dev", "--install", "npm install"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.BoxAddOptions(add, "boxpin"); err != nil {
		t.Fatal(err)
	}
	got := errBuf.String()
	if !strings.Contains(got, "--no-cutover") || !strings.Contains(got, "--dev") {
		t.Fatalf("expected a warning naming both flags, got %q", got)
	}
	if !strings.Contains(got, "--install") {
		t.Fatalf("expected the warning to name --install too, got %q", got)
	}
	if !strings.Contains(got, "client") {
		t.Fatalf("expected the warning to say the box joins as a client, got %q", got)
	}
}

func TestBoxAddInstallWiring(t *testing.T) {
	add := boxAddCmd(t)
	if err := add.ParseFlags([]string{"--dev", "npm run dev", "--install", "npm install"}); err != nil {
		t.Fatal(err)
	}
	opt, err := cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if opt.Install != "npm install" {
		t.Fatalf("Install = %q, want %q", opt.Install, "npm install")
	}
	if opt.Dev != "npm run dev" {
		t.Fatalf("Dev = %q, want %q", opt.Dev, "npm run dev")
	}

	add = boxAddCmd(t)
	if err := add.ParseFlags([]string{"--dev", "npm run dev"}); err != nil {
		t.Fatal(err)
	}
	opt, err = cli.BoxAddOptions(add, "boxpin")
	if err != nil {
		t.Fatal(err)
	}
	if opt.Install != "" {
		t.Fatalf("Install = %q, want empty when the flag is omitted", opt.Install)
	}
}

func TestBoxAddHasNoConductorFlag(t *testing.T) {
	add := boxAddCmd(t)
	if add.Flags().Lookup("conductor") != nil {
		t.Fatal("box add must not expose --conductor — on-box login is forbidden (§10)")
	}
	if err := add.ParseFlags([]string{"--conductor", "claude"}); err == nil {
		t.Fatal("box add --conductor must be an unknown flag")
	}
}

func TestRootHostStillHasConductorFlag(t *testing.T) {
	root := cli.NewRootCmd()
	if root.Flags().Lookup("conductor") == nil {
		t.Fatal("club --conductor must remain (session fleet on a laptop)")
	}
}

func boxAddCmd(t *testing.T) *cobra.Command {
	t.Helper()
	for _, group := range cli.NewRootCmd().Commands() {
		if group.Name() != "box" {
			continue
		}
		for _, c := range group.Commands() {
			if c.Name() == "add" {
				return c
			}
		}
	}
	t.Fatal("club box has no add subcommand")
	return nil
}
