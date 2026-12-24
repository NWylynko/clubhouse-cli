package cli

import (
	"errors"
	"fmt"

	"github.com/nwylynko/clubhouse-cli/runfile"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
	"github.com/spf13/cobra"
)

func newSiteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "site",
		Short: "Print the URL this machine opens the session's dev server on",
		Long: "Prints the session's site URL and nothing else, so it can be piped.\n\n" +
			"That site serves main — everyone's merged work, from whichever member\n" +
			"holds the dev lease. The URL stays the same for the whole session on\n" +
			"this machine, even when the dev lease moves. It is NOT your branch:\n" +
			"run `club dev` for that.\n\n" +
			"A project with no dev command (a game, a mobile app, a CLI) has no site:\n" +
			"club site then says so on stderr, prints nothing on stdout and exits 0.",
		Args: cobra.NoArgs,
		RunE: runSiteURL,
	}
	cmd.Flags().Bool("plain", false, "print http://localhost:<port> instead, which needs no *.localhost DNS (for scripts: Node fetch, Python, Go)")
	addPinFlag(cmd)
	return cmd
}

func runSiteURL(cmd *cobra.Command, _ []string) error {
	pin := resolvePin(cmd)
	if pin == "" {
		return errors.New(notInSession)
	}
	marker, live := session.LiveHere(pin)
	if !live {
		return fmt.Errorf("no live club for session %s on this machine — the site URL is held by that process, so start it with `club join %s`", pin, pin)
	}
	if marker.DevURL == "" {
		work := marker.WorkTree
		if work == "" {
			work = session.ForPin(pin).Work
		}
		if runfile.NoDevServer(work) {
			fmt.Fprintln(cmd.ErrOrStderr(), "this project has no dev server (fine for a game, a mobile app or a CLI), so there is no site URL.\n"+
				"Run it the way the project runs.")
			return nil
		}
		return fmt.Errorf("session %s has no dev server yet — nothing is serving the project. `club monitor` shows what the session is doing", pin)
	}
	url := marker.DevURL
	if plain, _ := cmd.Flags().GetBool("plain"); plain {
		url = sessionnet.LoopbackURL(url)
	}
	fmt.Fprintln(cmd.OutOrStdout(), url)
	return nil
}
