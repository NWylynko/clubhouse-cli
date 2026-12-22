package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/nwylynko/clubhouse-cli/sandbox"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/spf13/cobra"
)

const sandboxNotice = "Installing Anthropic's sandbox (srt) so your project's dev server, installs and migrations can't read your private files. To turn it off: --sandbox off."

var (
	installSrt   = sandbox.Ensure
	offerSandbox = func(ctx context.Context) (bool, sandbox.Report) {
		return sandbox.Offer(ctx, sandbox.Here(session.Home()))
	}
	sandboxInstallBudget = time.Minute
	sandboxReportWait    = 5 * time.Second
)

func addSandboxFlag(cmd *cobra.Command) {
	cmd.Flags().String("sandbox", "", "off|install: turn off (or back on) Anthropic's sandbox (srt), which keeps your project's dev server, installs and migrations away from your private files; remembered for this machine")
}

func rememberSandboxFlag(cmd *cobra.Command) (string, error) {
	f := cmd.Flags().Lookup("sandbox")
	if f == nil || f.Value.String() == "" {
		return "", nil
	}
	c, ok := sandbox.ParseChoice(f.Value.String())
	if !ok {
		return "", fmt.Errorf("--sandbox %s: want install or off", f.Value.String())
	}
	if !sandbox.Off() {
		if err := sandbox.Remember(session.Home(), c); err != nil {
			return "", err
		}
	}
	return string(c), nil
}

type sandboxSetup struct {
	done   chan struct{}
	failed error
	diag   sandbox.Report
	// elsewhere: the background session this club starts does the install,
	// so this process only decides, remembers and reports.
	elsewhere bool
}

func (s *sandboxSetup) finish(install bool) {
	go func() {
		defer close(s.done)
		if install {
			ictx, cancel := context.WithTimeout(context.Background(), sandboxInstallBudget)
			s.failed = installSrt(ictx, session.Home())
			cancel()
		}
		s.diag = diagnoseSandbox(context.Background())
	}()
}

func startSandboxSetup(ctx context.Context, cmd *cobra.Command, out io.Writer) *sandboxSetup {
	return newSandboxSetup(ctx, cmd, out, true)
}

// leaveSandboxToBackground is setup for a club that hands the session to a
// background process (share --agent, join --wait): it decides and remembers,
// and the background session, which inherits CLUB_SANDBOX and the remembered
// choice, installs when it first runs the dev server, an install or a migration. With
// notice false the background session's own notice is what the user sees
// (share relays its output).
func leaveSandboxToBackground(ctx context.Context, cmd *cobra.Command, out io.Writer, notice bool) *sandboxSetup {
	if !notice {
		out = io.Discard
	}
	return newSandboxSetup(ctx, cmd, out, false)
}

func newSandboxSetup(ctx context.Context, cmd *cobra.Command, out io.Writer, installHere bool) *sandboxSetup {
	s := &sandboxSetup{done: make(chan struct{})}
	flag, _ := rememberSandboxFlag(cmd)
	if offer, _ := offerSandbox(ctx); !offer {
		s.finish(false)
		return s
	}
	home := session.Home()
	d := sandbox.Decide(os.Getenv(sandbox.EnvVar), flag, sandbox.Remembered(home))
	if d == sandbox.InstallNow && sandbox.Verify(home) != nil {
		fmt.Fprintf(out, "  %s\n", sandboxNotice)
	}
	if d == sandbox.InstallNow && !installHere {
		s.elsewhere = true
		s.finish(false)
		return s
	}
	s.finish(d == sandbox.InstallNow)
	return s
}

// wait waits for the install and the check, for at most max (0: no limit
// beyond the install's own budget and ctx).
func (s *sandboxSetup) wait(ctx context.Context, max time.Duration) {
	if s == nil {
		return
	}
	var limit <-chan time.Time
	if max > 0 {
		t := time.NewTimer(max)
		defer t.Stop()
		limit = t.C
	}
	select {
	case <-s.done:
	case <-ctx.Done():
	case <-limit:
	}
}

// report prints the setup screen's sandbox line. It waits a few seconds at
// most: a slow first install carries on while the session runs.
func (s *sandboxSetup) report(ctx context.Context, out io.Writer) {
	text := s.text(ctx, sandboxReportWait)
	if text == "" {
		return
	}
	fmt.Fprint(out, "\n"+labelled("sandbox", text))
}

func (s *sandboxSetup) text(ctx context.Context, max time.Duration) string {
	if s == nil {
		return summary(diagnoseSandbox(ctx))
	}
	s.wait(ctx, max)
	select {
	case <-s.done:
	default:
		return "srt " + sandbox.SrtVersion + " is still installing; your dev server uses it once it's in."
	}
	if s.elsewhere && s.diag.Case == sandbox.NotInstalled {
		return "srt " + sandbox.SrtVersion + " is installing in the background with the session; your dev server uses it once it's in."
	}
	text := summary(s.diag)
	if s.failed != nil {
		text = "couldn't install srt: " + s.failed.Error() + "; club tries again the next time it starts.\n" + text
	}
	return text
}

func summary(r sandbox.Report) string {
	if r.Case == sandbox.Container {
		return ""
	}
	return r.Summary()
}
