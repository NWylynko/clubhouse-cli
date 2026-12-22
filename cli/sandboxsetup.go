package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/nwylynko/clubhouse-cli/harness"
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

	agentDone chan struct{}
	agentWarn string
}

var inContainer = func() bool { return sandbox.Here(session.Home()).InContainer() }

var agentWarning = func(ctx context.Context, conductor string) string {
	if inContainer() {
		return ""
	}
	c := harness.Lookup(conductor, "")
	if c == nil {
		c = harness.FirstUsable(ctx)
	}
	if c == nil {
		return ""
	}
	return harness.OutdatedWarning(ctx, c.Name, c.Bin)
}

func (s *sandboxSetup) checkAgent(cmd *cobra.Command) {
	s.agentDone = make(chan struct{})
	conductor, _ := cmd.Flags().GetString("conductor")
	go func() {
		defer close(s.agentDone)
		s.agentWarn = agentWarning(context.Background(), conductor)
	}()
}

func (s *sandboxSetup) agentWarningBy(deadline time.Time) string {
	if s == nil || s.agentDone == nil {
		return ""
	}
	t := time.NewTimer(max(time.Until(deadline), 0))
	defer t.Stop()
	select {
	case <-s.agentDone:
		return s.agentWarn
	case <-t.C:
		return ""
	}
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
	s := newSandboxSetup(ctx, cmd, out, true)
	s.checkAgent(cmd)
	return s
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
	s := newSandboxSetup(ctx, cmd, out, false)
	s.checkAgent(cmd)
	return s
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
	deadline := time.Now().Add(sandboxReportWait)
	if text := s.text(ctx, sandboxReportWait); text != "" {
		fmt.Fprint(out, "\n"+labelled("sandbox", text))
	}
	if w := s.agentWarningBy(deadline); w != "" {
		fmt.Fprint(out, "\n"+labelled("warning", w))
	}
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
