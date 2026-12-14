package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/spf13/cobra"
)

const hostedBoxWait = 10 * time.Minute

const BoxUpgradeHint = "want it to keep running when your laptop closes? `club box add` moves it onto a hosted box"

func runHostedBoxAdd(cmd *cobra.Command) error {
	pin := resolvePin(cmd)
	if pin == "" {
		return errors.New(notInSession)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	out := cmd.OutOrStdout()
	client := controlClient(cmd)

	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	h, err := client.Health(hctx)
	cancel()
	if err != nil {
		return fmt.Errorf("can't reach Clubhouse right now (%s): %w", client.Base, err)
	}
	if h.Boxes == controlplane.BoxesOff || h.Boxes == controlplane.BoxesFull {
		reason := h.BoxesReason
		if reason == "" {
			reason = "none free"
		}
		return plainError(fmt.Sprintf("hosted boxes are unavailable right now: %s. The session keeps running on the laptops; try again later, or `club box add <user@host>` for a machine of your own.", reason))
	}
	sess, err := client.Session(ctx, pin)
	if err != nil {
		return fmt.Errorf("read session %s: %w", pin, err)
	}
	if b := sess.Box; b != nil && b.State != controlplane.BoxFailed {
		if b.Pending() {
			return plainError(fmt.Sprintf("session %s already has a box on its way (%s) — `club services` shows when it's serving", pin, b.State))
		}
		return plainError(fmt.Sprintf("session %s already runs on a box — `club box rm` first to replace it", pin))
	}

	seedURL := ResolveSeedURL(ctx, pin, "", "")
	fmt.Fprintf(out, "asking for a hosted box for session %s…\n", pin)
	if _, err := client.RequestBox(ctx, pin, controlplane.BoxRequest{SeedURL: seedURL, Replace: sess.Box != nil}); err != nil {
		return fmt.Errorf("ask for a hosted box: %w", err)
	}
	b, err := client.WaitForBox(ctx, pin, hostedBoxWait)
	if err != nil {
		if ctx.Err() != nil {
			return plainError(fmt.Sprintf("stopped waiting — the box keeps provisioning; `club services --pin %s` shows when it's serving", pin))
		}
		return err
	}
	fmt.Fprintf(out, "session %s now has a hosted box", pin)
	if b.Target != "" {
		fmt.Fprintf(out, " (%s)", b.Target)
	}
	fmt.Fprint(out, ".\nIt keeps the session running when every laptop closes. Git and the dev server move to it on their own\n"+
		"(`club services` shows where each runs). The join link and everyone's work trees stay the same.\n")
	return nil
}
