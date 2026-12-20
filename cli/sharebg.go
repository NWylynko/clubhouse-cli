package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/update"
)

var shareLiveWait = 3 * time.Minute

var (
	logxLine = regexp.MustCompile(`^\d\d:\d\d:\d\d\.\d{3} (DEBUG|INFO|WARN|ERROR) `)
	joinPIN  = regexp.MustCompile(`(?m)^\s*club join (\S+)\s*$`)
)

type shareStarted struct {
	Started  bool   `json:"started"`
	PIN      string `json:"pin"`
	JoinLink string `json:"join_link"`
	Log      string `json:"log"`
	PID      int    `json:"pid"`
}

func startShareInBackground(ctx context.Context, out io.Writer, flags []string, asJSON bool, sb *sandboxSetup) error {
	logPath := filepath.Join(session.Home(), "logs", "share-"+time.Now().Format("20060102-150405")+".log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return err
	}
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer logf.Close() //nolint:errcheck // the child process holds its own handle to this log
	args := append([]string{"share", "--foreground", "--agent", "--yes"}, flags...)
	if controlFlag != "" {
		args = append(args, "--control", controlFlag)
	}
	c := spawnSelf(args)
	c.Stdin = nil
	c.Stdout, c.Stderr = logf, logf
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return fmt.Errorf("start the session in the background: %w", err)
	}
	exited := make(chan struct{})
	go func() { _ = c.Wait(); close(exited) }()
	if !asJSON {
		fmt.Fprintln(out, "starting the session in the background…")
	}

	deadline := time.NewTimer(shareLiveWait)
	defer deadline.Stop()
	tick := time.NewTicker(joinWaitPoll)
	defer tick.Stop()
	for {
		b, _ := os.ReadFile(logPath)
		if shown, ok := liveShareOutput(string(b)); ok {
			pin := joinPIN.FindStringSubmatch(shown)[1]
			link := strings.TrimSuffix(update.SiteURL, "/") + "/" + pin
			if asJSON {
				return jsonEncode(out, shareStarted{Started: true, PIN: pin, JoinLink: link, Log: logPath, PID: c.Process.Pid})
			}
			fmt.Fprint(out, shown)
			fmt.Fprintf(out, "\njoin link for the team chat: %s\n", link)
			fmt.Fprintf(out, "The session keeps running in the background on this machine (pid %d, log: %s).\n", c.Process.Pid, logPath)
			if hasFlag(flags, "--from=new") {
				fmt.Fprintln(out, "Setup is still building the app. When it's done, the log says \"landed on main\", and \"left for the team: …\" if part of the brief had to wait.")
			}
			sb.report(ctx, out)
			return nil
		}
		select {
		case <-exited:
			b, _ := os.ReadFile(logPath)
			if _, ok := liveShareOutput(string(b)); ok {
				continue
			}
			return plainError("the session did not start. The end of its log (" + logPath + "):\n" + logTail(string(b)))
		case <-deadline.C:
			return exitCode{code: exitStillWaiting, msg: fmt.Sprintf("the session is still starting in the background (pid %d). Watch its log for the join link: %s", c.Process.Pid, logPath)}
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func liveShareOutput(log string) (string, bool) {
	live := strings.Index(log, "session live")
	if live < 0 {
		return "", false
	}
	rest := log[live:]
	ctl := strings.Index(rest, "\ncontrol:")
	if ctl < 0 || !joinPIN.MatchString(rest) {
		return "", false
	}
	nl := strings.IndexByte(rest[ctl+1:], '\n')
	if nl < 0 {
		return "", false
	}
	var b strings.Builder
	for _, l := range strings.SplitAfter(log[:live+ctl+1+nl+1], "\n") {
		if !logxLine.MatchString(l) {
			b.WriteString(l)
		}
	}
	return b.String(), true
}

func logTail(log string) string {
	var lines []string
	for _, l := range strings.Split(log, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	return strings.Join(lines, "\n")
}

func hasFlag(flags []string, want string) bool {
	for _, f := range flags {
		if f == want {
			return true
		}
	}
	return false
}
