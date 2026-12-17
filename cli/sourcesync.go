package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/joindaemon"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/share"
	"github.com/nwylynko/clubhouse-cli/syncengine"
	"github.com/nwylynko/clubhouse-cli/update"
	"github.com/spf13/cobra"
)

func sourceSession(cmd *cobra.Command) (string, share.Source, bool) {
	if pin, _ := cmd.Flags().GetString("pin"); pin != "" {
		return "", share.Source{}, false
	}
	if os.Getenv("CLUB_PIN") != "" || pinFromCwd() != "" {
		return "", share.Source{}, false
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", share.Source{}, false
	}
	top := wd
	if out, err := sbGit.Output(context.Background(), wd, "rev-parse", "--show-toplevel"); err == nil {
		top = strings.TrimSpace(out)
	}
	return share.FindSource(filepath.Join(session.Home(), "sessions"), top)
}

var sourceResolver = func(ctx context.Context) share.Resolver {
	name := joindaemon.UsableHarness(ctx)
	if name == "" {
		return nil
	}
	resolve := conductor.HarnessResolver(harness.Lookup(name, ""))
	if resolve == nil {
		return nil
	}
	return func(ctx context.Context, dir string, conflicted []string) (map[string]string, error) {
		return resolve(ctx, dir, "main", "teammates' merged work from the club session", conflicted)
	}
}

func runSourceSync(cmd *cobra.Command, pin string, src share.Source) error {
	ctx := context.Background()
	out := cmd.OutOrStdout()
	s, err := session.Load(pin)
	if err != nil {
		return fmt.Errorf("this folder was shared to session %s, which isn't on this machine any more (%v) — `"+update.Club("share")+"` starts a new one", pin, err)
	}
	p := session.ForPin(pin)
	work := workDir(p)
	if err := share.CheckBranch(ctx, src); err != nil {
		return err
	}
	prev := ""
	if src.TwoWay {
		prev = src.Snapshot
	}
	snap, err := share.TakeSnapshot(ctx, src.Dir, prev)
	if err != nil {
		return err
	}
	if src.TwoWay {
		if undone := share.UndoneSynced(ctx, src.Dir, src.Snapshot, snap.Commit); len(undone) > 0 {
			files := strings.Join(undone, ", ")
			if yes, _ := cmd.Flags().GetBool("yes"); !yes {
				return plainError(fmt.Sprintf("nothing was synced: this sync would remove your earlier synced changes to %s from the session (they're no longer in this folder), "+
					"even if teammates built on them. If you didn't mean to discard them, `git stash pop` or redo them first. To remove them for the team too, `"+update.Club("sync --yes")+"`.", files))
			}
			fmt.Fprintf(out, "this removes your earlier synced changes to %s from the session, as --yes asked\n", files)
		}
	}
	if len(snap.LeftOut) > 0 {
		fmt.Fprintf(out, "left out: %s\n", strings.Join(snap.LeftOut, ", "))
	}
	if line := share.NotSyncedLine(snap.NotSynced); line != "" {
		fmt.Fprintln(out, line)
	}
	id := sbGit.SessionIdentity(s.Branch, s.PIN)
	if s.Branch == "" {
		id = sbGit.SessionIdentity("agent", s.PIN)
	}
	if err := share.PushToWork(ctx, src.Dir, work, snap.Commit, share.IncomingRef); err != nil {
		return fmt.Errorf("carry your changes over to the session: %w", err)
	}
	if src.TwoWay {
		if secrets, err := share.SecretsIncoming(ctx, work); err != nil {
			return err
		} else if len(secrets) > 0 {
			_ = sbGit.Run(ctx, work, "update-ref", "-d", share.IncomingRef)
			return fmt.Errorf("nothing was synced: %s is in a commit you made since the session started, and syncing your history would share it with the team. "+
				"Take it out of those commits, then `"+update.Club("sync")+"` again", strings.Join(secrets, ", "))
		}
		if err := share.MergeIncoming(ctx, work, id); err != nil {
			return err
		}
		src.Snapshot = snap.Commit
		if err := share.SaveSource(p.Root, src); err != nil {
			return err
		}
	} else if _, err := share.ApplyOneWay(ctx, src.Dir, work, src, snap, id); err != nil {
		return err
	}

	intent, _ := cmd.Flags().GetString("intent")
	if intent == "" {
		subject, _ := sbGit.Output(ctx, src.Dir, "log", "-1", "--format=%s")
		intent = fmt.Sprintf("work from %s: %s", filepath.Base(src.Dir), strings.TrimSpace(subject))
	}
	base, err := syncWorkTree(cmd, s, p, intent)
	if err != nil {
		return err
	}

	if !src.TwoWay {
		fmt.Fprintf(out, "your changes are shared. Sync is one-way here: teammates' merged work is in `"+update.Club("open")+"` (%s)\n", work)
		return nil
	}
	return mergeDown(cmd, pin, src.Dir, work, base, snap.Commit)
}

func runSourcePull(cmd *cobra.Command, pin string, src share.Source) error {
	ctx := context.Background()
	out := cmd.OutOrStdout()
	s, err := session.Load(pin)
	if err != nil {
		return fmt.Errorf("this folder was shared to session %s, which isn't on this machine any more (%v) — `"+update.Club("share")+"` starts a new one", pin, err)
	}
	p := session.ForPin(pin)
	work := workDir(p)
	if err := share.CheckBranch(ctx, src); err != nil {
		return err
	}
	base, err := pullWorkTree(cmd, s, p)
	if err != nil {
		return err
	}
	if !src.TwoWay {
		fmt.Fprintf(out, "sync is one-way here: teammates' merged work is in `"+update.Club("open")+"` (%s)\n", work)
		return nil
	}
	return mergeDown(cmd, pin, src.Dir, work, base, "")
}

func mergeDown(cmd *cobra.Command, pin, dir, work string, base syncengine.Base, ours string) error {
	ctx := context.Background()
	out := cmd.OutOrStdout()
	d, err := share.MergeDown(ctx, dir, work, "refs/remotes/"+base.Ref, pin, ours, sourceResolver(ctx))
	switch {
	case err != nil:
		var stop *share.StopError
		if errors.As(err, &stop) {
			return plainError(stop.Msg)
		}
		return err
	case d.UpToDate:
		fmt.Fprintln(out, "this folder already has everything teammates have merged")
	case len(d.Resolved) > 0:
		fmt.Fprintf(out, "brought teammates' merged work into this folder; an agent resolved conflicts in %s — check them\n", strings.Join(d.Resolved, ", "))
	default:
		fmt.Fprintln(out, "brought teammates' merged work into this folder")
	}
	return nil
}
