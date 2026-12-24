package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/spf13/cobra"
)

const duringDemoFlag = "during-demo"

func addDuringDemoFlag(cmd *cobra.Command) {
	cmd.Flags().Bool(duringDemoFlag, false, "publish even though the session is in demo mode (only when your human says so; agents never add this on their own)")
}

func newDemoCmd() *cobra.Command {
	demo := &cobra.Command{
		Use:   "demo <on|off|status>",
		Short: "Demo mode: while it is on, `club sync` is refused so a late sync can't break the demo",
		Args:  cobra.ExactArgs(1),
		RunE:  runDemo,
	}
	addPinFlag(demo)
	return demo
}

func runDemo(cmd *cobra.Command, args []string) error {
	pin, err := needPin(cmd)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	client := controlClient(cmd)
	_ = client.EnsureAwake(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	switch args[0] {
	case "on", "off":
		on := args[0] == "on"
		if err := client.SetDemoMode(ctx, pin, on); err != nil {
			return fmt.Errorf("turn demo mode %s for %s: %w", args[0], pin, err)
		}
		if on {
			fmt.Fprintf(out, "demo mode is on for %s: every member's `club sync` is refused, and the merger holds anything pushed,\n"+
				"until someone runs `club demo off`.\n", pin)
		} else {
			fmt.Fprintf(out, "demo mode is off for %s: syncing is back to normal, and anything held merges now.\n", pin)
		}
		_, _ = client.Session(ctx, pin)
		return nil
	case "status":
		sess, err := client.Session(ctx, pin)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, demoStatusLine(sess))
		return nil
	}
	return plainError(fmt.Sprintf("  club demo takes on, off or status — not %q.", args[0]))
}

func demoStatusLine(sess controlplane.Session) string {
	if sess.Demo == nil {
		return "demo mode: off"
	}
	return "demo mode: ON — " + demoOnLine(sess.PIN, session.Demo{By: sess.Demo.By, Since: sess.Demo.Since})
}

func demoOnLine(pin string, d session.Demo) string {
	who := d.By
	if who == "" {
		who = "a member"
	}
	return fmt.Sprintf("%s is in demo mode (turned on by %s at %s)", pin, who, d.Since.Local().Format("15:04"))
}

func demoGate(cmd *cobra.Command, pin, verb string) (bool, error) {
	ack, _ := cmd.Flags().GetBool(duringDemoFlag)
	d, on := session.ReadDemo(pin)
	if !on {
		return false, nil
	}
	client := controlClient(cmd)
	_ = client.EnsureAwake(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	sess, err := client.Session(ctx, pin)
	cancel()
	if err == nil && sess.Demo == nil {
		return false, nil
	}
	if ack {
		fmt.Fprintf(cmd.OutOrStdout(), "note: %s — publishing anyway, as --%s asked\n", demoOnLine(pin, d), duringDemoFlag)
		return true, nil
	}
	return false, plainError(fmt.Sprintf("  refused: %s, and a %s now may break the demo.\n"+
		"  your work is untouched. Wait for `club demo off`, or, only if your human says to,\n"+
		"  run `club %s --%s` (agents: never add --%s on your own; ask the human first).",
		demoOnLine(pin, d), verb, verb, duringDemoFlag, duringDemoFlag))
}
