package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/firstrun"
	"github.com/nwylynko/clubhouse-cli/joindaemon"
	"github.com/spf13/cobra"
)

func newResumeCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "resume <pin>",
		Short: "Bring back a session that expired or was ended, from this machine's copy of its code",
		Args:  cobra.ExactArgs(1),
		RunE:  runResume,
	}
	c.Flags().String("name", "", "your name in the session, also your branch (default: this computer's username, or its hostname for shared accounts like root or node)")
	addConsoleFlag(c)
	return c
}

func runResume(cmd *cobra.Command, args []string) error {
	pin, problem := firstrun.ParsePIN(args[0])
	if problem != "" {
		return plainError(fmt.Sprintf("  %q isn't a session PIN — a PIN is 6 lowercase letters and numbers, like kx7m2p.", args[0]))
	}
	name, _ := cmd.Flags().GetString("name")
	if name == "" {
		name = clientName()
	}
	if !joindaemon.HasCopyHere(pin) {
		return plainError(fmt.Sprintf("  can't resume %s: there's no session with that PIN on this machine.", pin))
	}
	client := controlClient(cmd)
	res, err := joindaemon.Resume(context.Background(), joindaemon.Options{PIN: pin, Name: name, Control: client})
	switch {
	case errors.Is(err, joindaemon.ErrNoSuchSession):
		return plainError(fmt.Sprintf("  can't resume %s: that session doesn't exist.", pin))
	case errors.Is(err, controlplane.ErrRateLimited):
		return plainError(fmt.Sprintf("  can't resume %s right now: %v", pin, err))
	case err != nil:
		return err
	}
	out := cmd.OutOrStdout()
	if res.Live {
		fmt.Fprintf(out, "%s is still live — joining it.\n", pin)
	} else {
		msg := res.Message
		if msg == "" {
			msg = fmt.Sprintf("session %s is back — others can `club join %s` again", pin, pin)
		}
		fmt.Fprintln(out, msg)
	}
	return runJoinAs(cmd, pin, name)
}
