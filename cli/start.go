package cli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/console"
	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/firstrun"
	"github.com/nwylynko/clubhouse-cli/hoststart"
	"github.com/nwylynko/clubhouse-cli/joindaemon"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/share"
	"github.com/nwylynko/clubhouse-cli/update"
	"github.com/spf13/cobra"
)

const startServeWait = 2 * time.Minute

type startRequest struct {
	plan       firstrun.Plan
	wizard     bool
	once       bool
	pin        string
	seed       string
	seedURL    string
	seedRepo   string
	seedBranch string
	source     share.Source
	thenBox    bool
	cond       string
	model      string
	install    []string
	dev        []string
	sandbox    *sandboxSetup
}

func runStart(ctx context.Context, cmd *cobra.Command, req startRequest) error {
	client := controlClient(cmd)
	name := clientName()
	ann, lv := newAnnouncer(), &leaver{}
	defer func() { _ = lv.Leave(context.Background()) }()
	pin := req.pin

	work := func(ctx context.Context, out io.Writer) error {
		created, err := joindaemon.Create(ctx, joindaemon.CreateOptions{
			PIN: req.pin, Name: name, SeedDir: req.seed, SeedURL: req.seedURL,
			SeedRepo: req.seedRepo, SeedBranch: req.seedBranch,
			Brief: req.plan.Brief, Starter: req.plan.Starter,
			Conductor: req.cond, Model: req.model, Agents: agentsOption(req.plan),
			DevCommand: req.dev, InstallCommand: req.install, MirrorURL: req.plan.MirrorURL,
			Control: client,
		})
		if err != nil {
			return err
		}
		pin = created.PIN
		// Creating it made this machine a member, so a start that stops before
		// the join below is done still has to leave.
		lv.holds(func() {
			if err := client.Leave(context.Background(), pin, created.MemberID); err != nil {
				logx.New("start").Warnf("could not leave %s, so others may still see you in it: %v", pin, err)
			}
		})
		recordSource(out, created.Paths.Root, req.source)
		ann.Announce(console.MemberMsg{PIN: pin})

		j, err := joindaemon.Join(ctx, joindaemon.Options{PIN: pin, Name: name, Control: client})
		if err != nil {
			return fmt.Errorf("join the session this machine just created: %w", err)
		}
		lv.holds(func() { logx.New("start").Infof("stopping"); j.Close() })
		ann.Announce(console.MemberMsg{PIN: pin, MemberID: j.MemberID, Branch: j.Session.Branch, WorkPath: j.Paths.Work})

		wctx, cancel := context.WithTimeout(ctx, startServeWait)
		gitURL, err := j.WaitForGit(wctx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}

		fmt.Fprint(out, hoststart.ShareBlock(pin))
		fmt.Fprintf(out, "you are %s — edit here: %s\n\ngit:       %s\ncontrol:   %s\n", j.Session.Branch, j.Paths.Work, gitURL, client.Base)
		if joindaemon.UsableHarness(ctx) == "" && testHooks().SetupAgent == nil {
			fmt.Fprintf(out, "\n  conductor off here: %s\n", hoststart.NoConductorWarning)
		}
		req.sandbox.report(ctx, out)
		if req.source.Dir != "" && !req.thenBox {
			fmt.Fprintf(out, "\n%s\n", BoxUpgradeHint())
		}

		if req.wizard {
			setup, err := canonical.OpenRemote(ctx, filepath.Join(j.Paths.Root, ".scratch", "setup"), pin, gitURL)
			if err != nil {
				fmt.Fprintf(out, "warning: could not open main to set the project up: %v\n", err)
			} else {
				scaffoldNow(ctx, cmd, out, setup, pin, req.plan)
				plan := recordRunCommands(ctx, cmd, out, setup, pin, req.plan)
				if len(plan.Dev) > 0 {
					fmt.Fprintf(out, "dev: %q — whichever member runs the dev server starts it\n", devserver.CommandText(plan.Dev))
				}
				_ = setup.Close(context.Background())
			}
		}
		if req.once {
			return nil
		}
		log := logx.New("start")
		log.Infof("session %s live — git=%s control=%s", pin, gitURL, client.Base)
		log.Infof("edit here: %s (branch %s) — then `"+update.Club("sync")+"`", j.Paths.Work, j.Session.Branch)
		if req.thenBox {
			go thenHostedBox(ctx, log, client, pin)
		}
		select {
		case <-signalled(ctx):
		case <-j.Done():
		}
		return nil
	}

	var err error
	if req.once {
		err = work(ctx, cmd.OutOrStdout())
	} else {
		err = runConsole(ctx, cmd, consoleSession{
			PIN: pin, Me: name,
			Elector:  true,
			Leave:    lv.Leave,
			Work:     work,
			Announce: ann,
		})
	}
	if pin != "" {
		_ = lv.Leave(context.Background())
		farewell(context.Background(), cmd.OutOrStdout(), client, pin)
	}
	return err
}

func recordSource(out io.Writer, sessionRoot string, src share.Source) {
	if src.Dir == "" {
		return
	}
	if err := share.SaveSource(sessionRoot, src); err != nil {
		fmt.Fprintf(out, "warning: `"+update.Club("sync")+"` won't work from %s: %v\n", src.Dir, err)
	}
}

func sourceFlags(cmd *cobra.Command, seedRepo, seedBranch string) share.Source {
	if cmd.Flags().Lookup("source-folder") == nil {
		return share.Source{}
	}
	dir, _ := cmd.Flags().GetString("source-folder")
	if dir == "" {
		return share.Source{}
	}
	branch, _ := cmd.Flags().GetString("source-branch")
	base, _ := cmd.Flags().GetString("source-base")
	return share.Source{Dir: dir, Branch: branch, Base: base, TwoWay: seedRepo != "" && seedBranch == branch}
}
