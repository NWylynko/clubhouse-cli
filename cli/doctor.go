package cli

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/joindaemon"
	"github.com/nwylynko/clubhouse-cli/sandbox"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/spf13/cobra"
)

var diagnoseSandbox = func(ctx context.Context) sandbox.Report {
	return sandbox.Diagnose(ctx, sandbox.Here(session.Home()))
}

func newDoctorCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "doctor",
		Short: "Check this machine: its club, its agent CLI, how its agents are sandboxed, and whether your project's dev server runs in a sandbox",
		Args:  cobra.NoArgs,
		RunE:  runDoctor,
	}
	addSandboxFlag(c)
	return c
}

func runDoctor(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "  club      %s (%s/%s)\n", Version, runtime.GOOS, runtime.GOARCH)
	if h := joindaemon.UsableHarness(ctx); h != "" {
		fmt.Fprintf(out, "  agent     %s: this machine can run the session's merge agent\n", h)
		if how := harness.SetupSandbox(ctx, harness.Name(h), runtime.GOOS, exec.LookPath); how != "" {
			fmt.Fprint(out, labelled("agents", how))
		}
	} else {
		fmt.Fprintf(out, "  agent     none logged in: this machine can't run the session's merge agent\n")
	}
	if _, err := rememberSandboxFlag(cmd); err != nil {
		return err
	}
	sb := newSandboxSetup(ctx, cmd, out, true)
	text := sb.text(ctx, 0)
	if text == "" {
		text = sb.diag.Summary()
	}
	fmt.Fprint(out, labelled("sandbox", text))
	return nil
}

func labelled(label, text string) string {
	pad := strings.Repeat(" ", 10)
	lines := strings.Split(strings.TrimSpace(text), "\n")
	var b strings.Builder
	for i, l := range lines {
		if i == 0 {
			fmt.Fprintf(&b, "  %-8s  %s\n", label, l)
		} else {
			fmt.Fprintf(&b, "  %s%s\n", pad, l)
		}
	}
	return b.String()
}
