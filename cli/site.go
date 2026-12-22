package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/runfile"
	"github.com/nwylynko/clubhouse-cli/runtime"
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

func newDevSetupCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "dev-setup",
		Hidden: true,
		Short:  "Print how to run this branch's dev server on this machine (`club dev` runs it for you)",
		Long: "Running the project here shows YOUR work, including changes you have not\n" +
			"synced yet. A dev server runs on the standard port 3000. The session's own\n" +
			"site (`club site`) serves main, so it cannot show you anything you have not\n" +
			"published.\n\n" +
			"A project with no dev command (a game, a mobile app, a CLI) has no dev\n" +
			"server and no port: run it the way it normally runs.",
		Args: cobra.NoArgs,
		RunE: runDevSetup,
	}
	addPinFlag(cmd)
	return cmd
}

func runDevSetup(cmd *cobra.Command, _ []string) error {
	sess, paths, err := sessionCtx(cmd)
	if err != nil {
		return err
	}
	work := workDir(paths)
	declared := runfile.Read(work)
	install, installFrom := devSetupCommand(declared.Install, devserver.DetectInstall(work))
	dev, devFrom := devSetupCommand(declared.Dev, devserver.DetectDev(work))

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "`club dev` runs this for you now: it installs, starts the dev server in the\n"+
		"sandbox and prints its URL.\n\n")
	fmt.Fprintf(out, "Running this project here shows YOUR branch, including work you have not\n"+
		"synced. The session's site (`club site`) serves main — everyone's merged\n"+
		"work — so it never shows an unsynced change.\n\n")
	fmt.Fprintf(out, "  work tree  %s\n", work)
	fmt.Fprintf(out, "  install    %s%s\n", devSetupValue(install), devFromLabel(installFrom))
	fmt.Fprintf(out, "  dev        %s%s\n", devSetupValue(dev), devFromLabel(devFrom))
	if len(dev) > 0 {
		fmt.Fprintf(out, "\nRun them in the work tree. %s\n", devSetupPortAdvice(sess.PIN))
	} else {
		fmt.Fprintf(out, "\nThis project has no dev server, so there is no port to open. Run it the way it\n"+
			"normally runs: its tests, a local build, the simulator or the editor.\n")
	}
	if installFrom == "" && devFrom == "" {
		fmt.Fprintf(out, "\nNothing is declared in %s and nothing recognizable is checked out yet —\n"+
			"use whatever the project's own README or package manifest says.\n", filepath.ToSlash(runfile.Path))
	}
	return nil
}

func devSetupCommand(declared, detected []string) (cmd []string, from string) {
	if len(declared) > 0 {
		return declared, runfile.Path
	}
	if len(detected) > 0 {
		return detected, "detected from this work tree"
	}
	return nil, ""
}

func devSetupValue(cmd []string) string {
	if len(cmd) == 0 {
		return "(none)"
	}
	return devserver.CommandText(cmd)
}

func devFromLabel(from string) string {
	if from == "" {
		return ""
	}
	return "   (" + from + ")"
}

func devSetupPortAdvice(pin string) string {
	port := devserver.DefaultPort
	var b strings.Builder
	fmt.Fprintf(&b, "Your branch uses the standard port %d:\n"+
		"the dev command reads PORT and defaults to %d, so http://localhost:%d is yours.", port, port, port)
	if marker, live := session.LiveHere(pin); live && marker.DevPort > 0 && marker.DevPort != port {
		fmt.Fprintf(&b, "\nThe session's copy of main also runs on this machine, on port %d, so the two\n"+
			"do not collide. Open main with `club site`, not that port.", marker.DevPort)
	}
	if runtime.LocalPortListening(port) {
		fmt.Fprintf(&b, "\nPort %d already answers here. If that is your branch's dev server, it is\n"+
			"already running. If it is something else, start yours with PORT set to another\n"+
			"port for this run, and do not commit that change.", port)
	}
	return b.String()
}
