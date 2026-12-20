package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/nwylynko/clubhouse-cli/sandbox"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/spf13/cobra"
)

const sandboxNotice = "Installing Anthropic's sandbox (srt) so the session's merge agent can't touch the rest of your machine."

var (
	installSrt   = sandbox.Ensure
	offerSandbox = func(ctx context.Context) (bool, sandbox.Report) {
		return sandbox.Offer(ctx, sandbox.Here(session.Home()))
	}
	sandboxInstallBudget = 2 * time.Minute
	sandboxReportWait    = 5 * time.Second
)

func addSandboxFlag(cmd *cobra.Command) {
	cmd.Flags().String("sandbox", "", "install|off: whether club installs Anthropic's sandbox (srt) for the merge agent on this machine; remembered for this machine")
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

func askSandbox(in io.Reader, out io.Writer) bool {
	fmt.Fprintf(out, "  %s\n  Install it? [Y/n] ", sandboxNotice)
	line, _ := bufio.NewReader(in).ReadString('\n')
	yes := true
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "n", "no":
		yes = false
	}
	choice := sandbox.ChoseOff
	if yes {
		choice = sandbox.ChoseInstall
	}
	_ = sandbox.Remember(session.Home(), choice)
	return yes
}

type sandboxSetup struct {
	done   chan struct{}
	failed error
	hint   bool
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

func startSandboxSetup(ctx context.Context, cmd *cobra.Command, out io.Writer, interactive bool) *sandboxSetup {
	return newSandboxSetup(ctx, cmd, out, interactive, true)
}

// leaveSandboxToBackground is setup for a club that hands the session to a
// background process (share --agent, join --wait): it decides and remembers,
// and the background session, which inherits CLUB_SANDBOX and the remembered
// choice, installs. The conductor-lease backstop is the second net. With
// notice false the background session's own notice is what the user sees
// (share relays its output).
func leaveSandboxToBackground(ctx context.Context, cmd *cobra.Command, out io.Writer, notice bool) *sandboxSetup {
	if !notice {
		out = io.Discard
	}
	return newSandboxSetup(ctx, cmd, out, false, false)
}

func newSandboxSetup(ctx context.Context, cmd *cobra.Command, out io.Writer, interactive, installHere bool) *sandboxSetup {
	s := &sandboxSetup{done: make(chan struct{})}
	flag, _ := rememberSandboxFlag(cmd)
	if offer, _ := offerSandbox(ctx); !offer {
		s.finish(false)
		return s
	}
	home := session.Home()
	remembered := sandbox.Remembered(home)
	d := sandbox.Decide(os.Getenv(sandbox.EnvVar), flag, remembered, interactive)
	if d == sandbox.Ask {
		d = sandbox.Skip
		if askSandbox(cmd.InOrStdin(), out) {
			d = sandbox.InstallNow
		}
	} else if d == sandbox.InstallNow && sandbox.Verify(home) != nil {
		fmt.Fprintf(out, "  %s\n", sandboxNotice)
	}
	if d != sandbox.InstallNow {
		s.hint = remembered == sandbox.NoChoice && !sandbox.Off() && !interactive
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
	fmt.Fprint(out, "\n"+labelled("sandbox", s.text(ctx, sandboxReportWait)))
}

func (s *sandboxSetup) text(ctx context.Context, max time.Duration) string {
	if s == nil {
		return diagnoseSandbox(ctx).Summary()
	}
	s.wait(ctx, max)
	var text string
	select {
	case <-s.done:
		text = s.diag.Summary()
		if s.failed != nil {
			text = "couldn't install srt: " + s.failed.Error() + "\n" + text
		}
		if s.elsewhere && s.diag.Case == sandbox.NotInstalled {
			text = "srt " + sandbox.SrtVersion + " is installing in the background with the session; the merge agent uses it once it's in."
		}
	default:
		text = "srt " + sandbox.SrtVersion + " is still installing; the merge agent uses it once it's in."
	}
	if s != nil && s.hint && !strings.Contains(text, "--sandbox install") {
		text += "\nto install it: " + sandbox.InstallHint
	}
	return text
}

func askSandboxBeforeStarting(ctx context.Context, cmd *cobra.Command, out io.Writer) {
	if offer, _ := offerSandbox(ctx); !offer {
		return
	}
	if sandbox.Decide(os.Getenv(sandbox.EnvVar), "", sandbox.Remembered(session.Home()), true) == sandbox.Ask {
		askSandbox(cmd.InOrStdin(), out)
	}
}
