package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/spf13/cobra"
)

const (
	exitDeclined     = 2
	exitStillWaiting = 3
)

type exitCode struct {
	code int
	msg  string
}

func (e exitCode) Error() string { return e.msg }

var spawnSelf = func(args []string) *exec.Cmd {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	return exec.Command(exe, args...)
}

const joinWaitPoll = 250 * time.Millisecond

func joinLogPath(pin string) string {
	return filepath.Join(session.Home(), "logs", "join-"+pin+".log")
}

func newStatusCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "status",
		Short: "Say whether this machine's join is waiting, admitted, declined or not running",
		Long: "Prints one word on the first line: waiting (someone in the session has to let you in),\n" +
			"admitted (you're in; the work tree follows), declined, or not running.\n" +
			"With no PIN (no --pin, no $CLUB_PIN, not inside a work tree) it lists every\n" +
			"session this machine is in or waiting for.",
		Args: cobra.NoArgs,
		RunE: runStatus,
	}
	c.Flags().Bool("json", false, "print the status as JSON")
	addPinFlag(c)
	return c
}

func runStatus(cmd *cobra.Command, _ []string) error {
	asJSON, _ := cmd.Flags().GetBool("json")
	out := cmd.OutOrStdout()
	if pin := resolvePin(cmd); pin != "" {
		st := session.StatusOf(pin)
		if asJSON {
			return jsonEncode(out, st)
		}
		printStatus(out, st, "")
		return nil
	}
	all := session.KnownStatuses()
	if asJSON {
		if all == nil {
			all = []session.Status{}
		}
		return jsonEncode(out, all)
	}
	if len(all) == 0 {
		fmt.Fprintln(out, session.StateNotRunning)
		fmt.Fprintln(out, "no session on this machine — `club join <pin> --wait` joins one, `club` starts one")
		return nil
	}
	for _, st := range all {
		fmt.Fprintf(out, "%s  %s", st.PIN, st.State)
		if st.WorkTree != "" {
			fmt.Fprintf(out, "  %s", st.WorkTree)
		}
		fmt.Fprintln(out)
	}
	return nil
}

func printStatus(out io.Writer, st session.Status, logPath string) {
	fmt.Fprintln(out, st.State)
	fmt.Fprintf(out, "pin:  %s\n", st.PIN)
	if st.WorkTree != "" {
		fmt.Fprintf(out, "work: %s\n", st.WorkTree)
	}
	if logPath != "" {
		fmt.Fprintf(out, "log:  %s\n", logPath)
	}
	switch st.State {
	case session.StateWaiting:
		fmt.Fprintf(out, "someone in the session has to let you in (`club members accept <id> --pin %s`)\n", st.PIN)
	case session.StateAdmitted:
		fmt.Fprintln(out, "you're in — read AGENTS.md in the work tree and follow it")
	case session.StateDeclined:
		if st.Message != "" {
			fmt.Fprintln(out, st.Message)
		}
	}
}

func runJoinWait(cmd *cobra.Command, pin, name string) error {
	timeout, _ := cmd.Flags().GetDuration("timeout")
	out := cmd.OutOrStdout()
	logPath := joinLogPath(pin)
	if _, err := rememberSandboxFlag(cmd); err != nil {
		return err
	}
	sb := leaveSandboxToBackground(cmd.Context(), cmd, out, true)

	var exited <-chan struct{}
	if st := session.StatusOf(pin); st.State != session.StateWaiting && st.State != session.StateAdmitted {
		ch, err := startBackgroundJoin(pin, name, logPath)
		if err != nil {
			return err
		}
		exited = ch
	}

	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var deadline <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		deadline = t.C
	}
	tick := time.NewTicker(joinWaitPoll)
	defer tick.Stop()
	stillWaiting := func() error {
		st := session.StatusOf(pin)
		if st.State == session.StateNotRunning {
			st.State = session.StateWaiting
		}
		printStatus(out, st, logPath)
		fmt.Fprintf(out, "still waiting — the join keeps running in the background; run `club join %s --wait` again to keep waiting\n", pin)
		return exitCode{code: exitStillWaiting}
	}
	starting := exited != nil
	for {
		st := session.StatusOf(pin)
		switch st.State {
		case session.StateAdmitted:
			printStatus(out, st, logPath)
			sb.report(ctx, out)
			return nil
		case session.StateDeclined:
			printStatus(out, st, logPath)
			return exitCode{code: exitDeclined}
		case session.StateNotRunning:
			if !starting {
				printStatus(out, st, logPath)
				return exitCode{code: 1, msg: stoppedJoinReason(pin, logPath)}
			}
		}
		select {
		case <-ctx.Done():
			return stillWaiting()
		case <-deadline:
			return stillWaiting()
		case <-exited:
			starting, exited = false, nil
		case <-tick.C:
		}
	}
}

func startBackgroundJoin(pin, name, logPath string) (<-chan struct{}, error) {
	if err := session.ClearDeclined(pin); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil, err
	}
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	defer logf.Close() //nolint:errcheck // the child process holds its own handle to this log
	args := []string{"join", pin, "--no-console"}
	if name != "" {
		args = append(args, "--name", name)
	}
	if controlFlag != "" {
		args = append(args, "--control", controlFlag)
	}
	c := spawnSelf(args)
	c.Stdin = nil
	c.Stdout, c.Stderr = logf, logf
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("start the background join: %w", err)
	}
	done := make(chan struct{})
	go func() { _ = c.Wait(); close(done) }()
	return done, nil
}

func stoppedJoinReason(pin, logPath string) string {
	b, err := os.ReadFile(logPath)
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return fmt.Sprintf("the join for %s is not running — start it with `club join %s --wait`", pin, pin)
	}
	if len(b) > 8<<10 {
		b = b[len(b)-8<<10:]
	}
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	return fmt.Sprintf("the join for %s stopped. The end of its log (%s):\n%s", pin, logPath, strings.Join(lines, "\n"))
}
