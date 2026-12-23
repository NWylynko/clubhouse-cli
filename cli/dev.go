package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/runfile"
	"github.com/nwylynko/clubhouse-cli/runtime"
	"github.com/nwylynko/clubhouse-cli/sandbox"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/spf13/cobra"
)

const devNotInSession = "club dev runs your branch of a Clubhouse session, and this folder isn't in one.\n" +
	"Run it in your session's work tree (`club open` takes you there), or pass --pin.\n" +
	"Not in a session? `club join <pin>` joins one; otherwise run the project the way it normally runs."

func newDevCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dev",
		Short: "Run your branch's dev server, with your unsynced changes, in the sandbox",
		Long: "Runs the project's dev server from your work tree, with the changes you\n" +
			"have not synced yet, inside Anthropic's sandbox (srt) like the session's own\n" +
			"dev server. It installs dependencies first when they are missing or a\n" +
			"lockfile changed, then prints the local URL on its own line once the server\n" +
			"answers. Edits hot-reload as usual.\n\n" +
			"It serves only your branch on this machine: the session's site (`club site`)\n" +
			"keeps serving main. It uses port 3000, or a free port when 3000 is busy.\n" +
			"No migrations or seeds run; the dev server reads your work tree's own .env.\n\n" +
			"Ctrl+C (or SIGTERM) stops everything it started.",
		Args: cobra.NoArgs,
		RunE: runDev,
	}
	cmd.Flags().String("sandbox", "", "off: run this time without the sandbox (not remembered)")
	addPinFlag(cmd)
	return cmd
}

func runDev(cmd *cobra.Command, _ []string) error {
	if v, _ := cmd.Flags().GetString("sandbox"); v != "" {
		if c, ok := sandbox.ParseChoice(v); !ok || c != sandbox.ChoseOff {
			return fmt.Errorf("--sandbox %s: club dev only takes --sandbox off", v)
		}
		if err := os.Setenv(sandbox.EnvVar, "off"); err != nil {
			return err
		}
	}
	pin := resolvePin(cmd)
	if pin == "" {
		return plainError(devNotInSession)
	}
	paths := session.ForPin(pin)
	if _, err := session.Load(pin); err != nil {
		return plainError(devNotInSession)
	}
	work := workDir(paths)
	if _, err := os.Stat(work); err != nil {
		return plainError(devNotInSession)
	}
	out := cmd.OutOrStdout()

	declared := runfile.Read(work)
	dev := runfile.Resolve(nil, declared.Dev, func() []string { return devserver.DetectDev(work) })
	if len(dev) == 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), "this project has no dev server (fine for a game, a mobile app or a CLI), so there is nothing to open.\n"+
			"Run it the way the project runs: its tests, a local build, the simulator or the editor.")
		return nil
	}
	install := runfile.Resolve(nil, declared.Install, func() []string { return devserver.DetectInstall(work) })

	sigs := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		sigs = append(sigs, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), sigs...)
	defer stop()

	if _, note := sandbox.DevNote(ctx, session.Home()); note != "" {
		fmt.Fprintln(out, "club: "+note)
	}

	if err := installForDev(ctx, out, paths.Root, work, install); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	port, release, err := claimDevPort(ctx, out)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer release()

	sup := &devserver.Supervisor{WorkDir: work, Command: dev, FixedPort: port, Out: out,
		OnStart: func(sandboxed bool) {
			where := "in the sandbox"
			if !sandboxed {
				where = "without the sandbox"
			}
			fmt.Fprintf(out, "club: starting `%s` %s, from your work tree\n", devserver.CommandText(dev), where)
		}}
	if err := sup.Start(ctx); err != nil {
		return err
	}
	if sup.WaitingForPort() {
		return fmt.Errorf("club dev: port %d was taken just now; run club dev again", port)
	}
	return watchDev(ctx, out, sup, port)
}

func watchDev(ctx context.Context, out io.Writer, sup *devserver.Supervisor, port int) error {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	ready, said := false, false
	started := time.Now()
	for {
		select {
		case <-ctx.Done():
			return stopDev(sup)
		case <-sup.Done():
			if err := sup.Err(); err != nil {
				fmt.Fprintf(out, "club: the dev server stopped: %v\n", err)
				return exitCode{code: 1}
			}
			fmt.Fprintln(out, "club: the dev server stopped")
			return nil
		case <-tick.C:
			if ready {
				continue
			}
			at := port
			if other := runtime.PortClaimedInLogs(sup.Logs.String(), port); other > 0 && runtime.LocalPortListening(other) {
				fmt.Fprintf(out, "club: the dev server ignored PORT=%d and listens on %d instead. Make its dev command read PORT.\n", port, other)
				at = other
			} else if !runtime.LocalPortListening(port) {
				if !said && time.Since(started) > noPortNotice {
					said = true
					fmt.Fprintf(out, "club: no port found after %s, neither %d nor one the dev server named. It may still be starting: club dev keeps running and prints the URL once it answers.\n", noPortNotice, port)
				}
				continue
			}
			ready = true
			fmt.Fprintf(out, "club: ready, your unsynced changes:\nhttp://localhost:%d\n", at)
		}
	}
}

func stopDev(sup *devserver.Supervisor) error {
	done := sup.Done()
	_ = sup.Stop()
	select {
	case <-done:
	case <-time.After(devStopWait):
	}
	return nil
}

const devStopWait = 7 * time.Second

var noPortNotice = 30 * time.Second

type devInstallRecord struct {
	Digest string `json:"digest"`
}

func installForDev(ctx context.Context, out io.Writer, root, work string, install []string) error {
	if len(install) == 0 {
		return nil
	}
	unlock, err := lockFile(ctx, filepath.Join(root, "dev-install.lock"), func() {
		fmt.Fprintln(out, "club: waiting for another club dev to finish installing")
	})
	if err != nil {
		return err
	}
	defer unlock()
	record := filepath.Join(root, "dev-install.json")
	var last devInstallRecord
	if b, err := os.ReadFile(record); err == nil {
		_ = json.Unmarshal(b, &last)
	}
	if last.Digest == devserver.DepsDigest(work, install) && !devserver.DepsMissing(work) {
		return nil
	}
	fmt.Fprintf(out, "club: installing dependencies (%s)\n", devserver.CommandText(install))
	if err := devserver.Install(ctx, work, install, nil); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("club dev: %w", err)
	}
	b, _ := json.Marshal(devInstallRecord{Digest: devserver.DepsDigest(work, install)})
	return os.WriteFile(record, b, 0o644)
}

func claimDevPort(ctx context.Context, out io.Writer) (int, func(), error) {
	dir := filepath.Join(session.Home(), "dev-ports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, nil, err
	}
	try := func(port int) func() {
		if runtime.LocalPortListening(port) {
			return nil
		}
		return tryLock(filepath.Join(dir, strconv.Itoa(port)+".lock"))
	}
	if release := try(devserver.DefaultPort); release != nil {
		return devserver.DefaultPort, release, nil
	}
	for range 16 {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		port, err := devserver.PickSessionPort()
		if err != nil {
			return 0, nil, err
		}
		if release := try(port); release != nil {
			fmt.Fprintf(out, "club: port %d is busy, using %d\n", devserver.DefaultPort, port)
			return port, release, nil
		}
	}
	return 0, nil, errors.New("club dev: no free port for the dev server")
}

func tryLock(path string) func() {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil
	}
	return func() { _ = f.Close() }
}

func lockFile(ctx context.Context, path string, waiting func()) (func(), error) {
	said := false
	for {
		if release := tryLock(path); release != nil {
			return release, nil
		}
		if _, err := os.Stat(filepath.Dir(path)); err != nil {
			return nil, err
		}
		if !said {
			said = true
			waiting()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
