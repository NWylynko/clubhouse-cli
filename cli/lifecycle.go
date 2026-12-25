package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/update"
	"github.com/spf13/cobra"
)

func newLeaveCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "leave",
		Short: "Take this machine out of the session; anyone who was in it can come back with `club join`",
		Args:  cobra.NoArgs,
		RunE:  runLeave,
	}
	addPinFlag(c)
	return c
}

func newEndCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "end",
		Short: "End the session for everyone; nobody can join until a member brings it back with club resume",
		Long: "Ends the session for everyone. Every member's club stops within seconds, and each member keeps\n" +
			"their copy of the code. Nobody can join with the PIN until a member brings the session back from\n" +
			"their copy with `club resume <pin>`, within 30 days. The same PIN comes back, and everyone else\n" +
			"knocks again to get in. To step away yourself and keep the session running, use `club leave`.",
		Args: cobra.NoArgs,
		RunE: runEnd,
	}
	c.Flags().Bool("yes", false, "don't ask for confirmation (needed when there is no terminal)")
	addPinFlag(c)
	return c
}

func needPin(cmd *cobra.Command) (string, error) {
	pin := resolvePin(cmd)
	if pin == "" {
		return "", errors.New(notInSession)
	}
	return pin, nil
}

func runLeave(cmd *cobra.Command, _ []string) error {
	pin, err := needPin(cmd)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	m, running := session.LiveHere(pin)
	if !running {
		fmt.Fprintf(out, "nothing of %s is running on this machine, so it is already out. `"+update.Club("join %s")+"` gets you back in.\n", pin, pin)
		return nil
	}
	if err := stopDaemon(pin, m.PID, 30*time.Second); err != nil {
		return fmt.Errorf("stop the club process for %s (pid %d): %w", pin, m.PID, err)
	}
	farewell(cmd.Context(), out, controlClient(cmd), pin)
	return nil
}

func runEnd(cmd *cobra.Command, _ []string) error {
	pin, err := needPin(cmd)
	if err != nil {
		return err
	}
	yes, _ := cmd.Flags().GetBool("yes")
	if !yes {
		if !isCharDevice(os.Stdin) || !isCharDevice(os.Stdout) {
			return plainError(fmt.Sprintf("  `"+update.Club("end")+"` ends %s for everyone, so it asks first. Pass --yes to confirm.\n"+
				"  agents: only run it when your human asked you to end the session.", pin))
		}
		fmt.Fprint(cmd.OutOrStdout(), endPrompt(pin))
		line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(cmd.OutOrStdout(), "not ended.")
			return nil
		}
	}
	if err := controlClient(cmd).EnsureAwake(cmd.Context()); err != nil {
		return fmt.Errorf("end %s: %w", pin, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err = controlClient(cmd).EndSession(ctx, pin)
	if errors.Is(err, controlplane.ErrUnauthorized) || errors.Is(err, controlplane.ErrNoSession) {
		return plainError(fmt.Sprintf("  %s has already ended, or this machine was never in it.", pin))
	}
	if err != nil {
		return fmt.Errorf("end %s: %w", pin, err)
	}
	if m, running := session.LiveHere(pin); running {
		_ = stopDaemon(pin, m.PID, 30*time.Second)
	}
	fmt.Fprint(cmd.OutOrStdout(), endedText(pin, session.ForPin(pin).Work))
	return nil
}

func endPrompt(pin string) string {
	return fmt.Sprintf("End %s for everyone? Every member is disconnected, and nobody can join until a member runs `%s`\n"+
		"(within 30 days; then everyone else knocks again). [y/N] ", pin, update.Club("resume "+pin))
}

func endedText(pin, work string) string {
	return fmt.Sprintf("ended %s. Every member's club stops within seconds, and nobody can join until it's brought back.\n"+
		"Your copy of the code stays in %s. Within 30 days, `%s` brings the session back from it\n"+
		"with the same PIN, and everyone else knocks again to get in.\n", pin, work, update.Club("resume "+pin))
}

func stopDaemon(pin string, pid int, wait time.Duration) error {
	if pid <= 0 || pid == os.Getpid() {
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if _, live := session.LiveHere(pin); !live {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("still running after %s", wait)
}

func farewell(ctx context.Context, out io.Writer, client *controlplane.Client, pin string) {
	work := session.ForPin(pin).Work
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sess, err := client.Session(ctx, pin)
	if errors.Is(err, controlplane.ErrUnauthorized) || errors.Is(err, controlplane.ErrNoSession) {
		fmt.Fprintf(out, "%s has ended. Your copy of the code stays in %s, and `"+update.Club("resume %s")+"` brings the session back from it.\n", pin, work, pin)
		return
	}
	if err != nil {
		fmt.Fprintf(out, "left %s. Your copy of the code stays in %s.\n", pin, work)
		return
	}
	fmt.Fprint(out, farewellText(sess, work, time.Now()))
}

func farewellText(sess controlplane.Session, work string, now time.Time) string {
	present := 0
	for _, m := range sess.Members {
		if m.Role != controlplane.RoleBox && m.State == controlplane.MemberAdmitted && m.Online {
			present++
		}
	}
	s := fmt.Sprintf("left %s. Your copy of the code stays in %s.\n", sess.PIN, work)
	if present > 0 {
		return s + fmt.Sprintf("%d still in it — `"+update.Club("join %s")+"` gets you back in.\n", present, sess.PIN)
	}
	until := sess.ExpiresAt.Local().Format("15:04")
	if sess.ExpiresAt.Sub(now) >= 24*time.Hour {
		until = sess.ExpiresAt.Local().Format("Mon 15:04")
	}
	return s + fmt.Sprintf("Nobody is in %s now. Anyone who was in it can come back with `"+update.Club("join %s")+"` until %s,\n"+
		"and the first one back brings it up again from their copy. `"+update.Club("end")+"` ends it now; after it ends,\n"+
		"`"+update.Club("resume %s")+"` brings it back from a member's copy.\n", sess.PIN, sess.PIN, until, sess.PIN)
}
