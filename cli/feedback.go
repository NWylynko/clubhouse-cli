package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

const (
	feedbackRecentWindow  = 7 * 24 * time.Hour
	feedbackLinesPerPin   = 20
	feedbackLogTailBytes  = 256 << 10
	feedbackBodyHeadroom  = 512
	feedbackSendTimeout   = 30 * time.Second
	feedbackSavedDirName  = "feedback"
	feedbackPreviewMarker = "----"
)

func newFeedbackCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "feedback",
		Short: "Tell the Clubhouse team about a bug or an idea",
		Long: "Send feedback to the people who run Clubhouse. On a terminal it asks what you want to say,\n" +
			"shows you exactly what else it would attach, and asks before sending anything.\n\n" +
			"Non-interactive: club feedback -m \"text\" [--diagnostics] [--email you@example.com]\n" +
			"Diagnostics are sent only when you say yes, or pass --diagnostics. They are this\n" +
			"Clubhouse's version, your OS and architecture, whether telemetry is on, the PINs of\n" +
			"your current and recent sessions, and recent warning and error lines from those\n" +
			"sessions' logs with paths, your username and anything token-shaped removed.",
		Args: cobra.NoArgs,
		RunE: runFeedback,
	}
	cmd.Flags().StringP("message", "m", "", "the feedback itself; skips every prompt")
	cmd.Flags().Bool("diagnostics", false, "with -m: attach the diagnostics (shown before sending)")
	cmd.Flags().String("email", "", "optional: an address the team can reply to")
	cmd.Flags().Bool("interactive", false, "ask on the terminal (default: auto — only on a terminal, and never with -m)")
	_ = cmd.Flags().MarkHidden("interactive")
	return cmd
}

func runFeedback(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	out := cmd.OutOrStdout()
	message, _ := cmd.Flags().GetString("message")
	email, _ := cmd.Flags().GetString("email")
	withDiag, _ := cmd.Flags().GetBool("diagnostics")

	pin := resolvePin(cmd)
	gathered := make(chan controlplane.FeedbackDiagnostics, 1)
	go func() { gathered <- gatherFeedbackDiagnostics(pin) }()

	ask := message == "" && interactive(cmd)
	var in *bufio.Reader
	if ask {
		in = bufio.NewReader(cmd.InOrStdin())
		fmt.Fprintln(out, "What's on your mind? A bug, an idea, anything. Finish with an empty line (or Ctrl-D).")
		message = readParagraph(in)
		if strings.TrimSpace(message) == "" {
			return errors.New("nothing to send")
		}
		if email == "" {
			email = strings.TrimSpace(prompt(in, out, "An email the team can reply to (optional, Enter to skip): "))
		}
	} else if strings.TrimSpace(message) == "" {
		return errors.New("say something: run `club feedback` on a terminal, or pass -m \"your feedback\"")
	}

	fb := controlplane.FeedbackRequest{Message: strings.TrimRight(message, "\n"), Email: email}
	if n := utf8.RuneCountInString(fb.Message); n > controlplane.FeedbackMessageMax {
		return fmt.Errorf("that is %d characters; feedback is limited to %d", n, controlplane.FeedbackMessageMax)
	}

	diag := <-gathered
	fitFeedback(&diag, fb)
	if ask || withDiag {
		fmt.Fprintln(out)
		fmt.Fprintln(out, "Diagnostics that would be attached, exactly as they would be sent:")
		fmt.Fprintln(out, feedbackPreviewMarker)
		fmt.Fprintln(out, diag.Render())
		fmt.Fprintln(out, feedbackPreviewMarker)
	}
	if ask {
		withDiag = yes(prompt(in, out, "Send these diagnostics with your feedback? [y/N] "), false)
	}
	if withDiag {
		fb.Diagnostics = &diag
	}

	fmt.Fprintln(out)
	fmt.Fprintf(out, "Sending: your message (%d characters)", utf8.RuneCountInString(fb.Message))
	if fb.Email != "" {
		fmt.Fprintf(out, ", reply-to %s", fb.Email)
	}
	if fb.Diagnostics != nil {
		fmt.Fprint(out, ", and the diagnostics above")
	} else {
		fmt.Fprint(out, ", without diagnostics")
	}
	fmt.Fprintln(out, ".")
	if ask && !yes(prompt(in, out, "Send? [y/N] "), false) {
		fmt.Fprintln(out, "Not sent.")
		return nil
	}

	_ = controlClient(cmd).EnsureAwake(ctx)
	sendCtx, cancel := context.WithTimeout(ctx, feedbackSendTimeout)
	defer cancel()
	res, err := controlClient(cmd).SendFeedback(sendCtx, fb)
	if err != nil {
		kept := keepFeedback(fb.Message)
		switch {
		case errors.Is(err, controlplane.ErrFeedbackUnavailable):
			err = errors.New("feedback is not available on this deployment")
		case errors.Is(err, controlplane.ErrRateLimited):
			err = fmt.Errorf("feedback was refused for now: %w", err)
		}
		if kept != "" {
			return fmt.Errorf("%w — your message is kept at %s", err, kept)
		}
		return err
	}
	fmt.Fprintf(out, "Thanks — filed as %s.\n", res.ID)
	return nil
}

func readParagraph(in *bufio.Reader) string {
	var lines []string
	for {
		line, err := in.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if line == "" && (err != nil || len(lines) > 0) {
			break
		}
		if line != "" || len(lines) > 0 {
			lines = append(lines, line)
		}
		if err != nil {
			break
		}
	}
	return strings.Join(lines, "\n")
}

func prompt(in *bufio.Reader, out io.Writer, q string) string {
	fmt.Fprint(out, q)
	line, _ := in.ReadString('\n')
	return strings.TrimSpace(line)
}

func yes(answer string, def bool) bool {
	switch strings.ToLower(answer) {
	case "":
		return def
	case "y", "yes":
		return true
	default:
		return false
	}
}

func keepFeedback(message string) string {
	dir := filepath.Join(session.Home(), feedbackSavedDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	path := filepath.Join(dir, time.Now().UTC().Format("20060102T150405Z")+".txt")
	if err := os.WriteFile(path, []byte(message+"\n"), 0o600); err != nil {
		return ""
	}
	return path
}

func gatherFeedbackDiagnostics(current string) controlplane.FeedbackDiagnostics {
	d := controlplane.FeedbackDiagnostics{
		CLIVersion: controlplane.ClientVersion,
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		Telemetry:  "off",
	}
	if on, _ := telemetry.Resolve(); on {
		d.Telemetry = "on"
	}
	if controlplane.ValidatePIN(current) == nil {
		d.CurrentPIN = current
	}
	pins := []string{}
	if d.CurrentPIN != "" {
		pins = append(pins, d.CurrentPIN)
	}
	for _, s := range recentFeedbackSessions(d.CurrentPIN) {
		d.RecentSessions = append(d.RecentSessions, s)
		pins = append(pins, s.PIN)
	}
	scrub := newFeedbackScrubber()
	for _, pin := range pins {
		for _, line := range problemLines(pin) {
			d.Errors = append(d.Errors, controlplane.FeedbackLogLine{PIN: pin, Line: scrub(line)})
		}
	}
	sort.SliceStable(d.Errors, func(i, j int) bool { return d.Errors[i].Line < d.Errors[j].Line })
	if n := len(d.Errors) - controlplane.FeedbackErrorLinesMax; n > 0 {
		d.Errors = d.Errors[n:]
	}
	return d
}

func recentFeedbackSessions(current string) []controlplane.FeedbackSession {
	root := filepath.Join(session.Home(), "sessions")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	cutoff := time.Now().Add(-feedbackRecentWindow)
	var out []controlplane.FeedbackSession
	for _, e := range entries {
		pin := e.Name()
		if !e.IsDir() || pin == current || controlplane.ValidatePIN(pin) != nil {
			continue
		}
		fi, err := os.Stat(session.ClientLogPath(pin))
		if err != nil {
			fi, err = os.Stat(filepath.Join(root, pin))
		}
		if err != nil || fi.ModTime().Before(cutoff) {
			continue
		}
		out = append(out, controlplane.FeedbackSession{PIN: pin, LastActive: fi.ModTime().UTC().Truncate(time.Minute)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastActive.After(out[j].LastActive) })
	if len(out) > controlplane.FeedbackRecentMax {
		out = out[:controlplane.FeedbackRecentMax]
	}
	return out
}

func problemLines(pin string) []string {
	tail, err := session.ReadClientLogTail(pin, feedbackLogTailBytes)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(tail, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || (fields[2] != "ERROR" && fields[2] != "WARN") {
			continue
		}
		out = append(out, line)
	}
	if len(out) > feedbackLinesPerPin {
		out = out[len(out)-feedbackLinesPerPin:]
	}
	return out
}

var (
	feedbackBearer = regexp.MustCompile(`(?i)\bbearer\s+\S+`)
	feedbackQuery  = regexp.MustCompile(`\?[^\s"'<>]+`)
	feedbackToken  = regexp.MustCompile(`[A-Za-z0-9_+=\-]{24,}`)
)

func newFeedbackScrubber() func(string) string {
	type swap struct{ from, to string }
	var swaps []swap
	home, _ := os.UserHomeDir()
	if h := os.Getenv("HOME"); h != "" && h != home {
		swaps = append(swaps, swap{h, "~"})
	}
	if home != "" && home != "/" {
		swaps = append(swaps, swap{home, "~"})
	}
	if ch := session.Home(); ch != "" && (home == "" || !strings.HasPrefix(ch, home)) {
		swaps = append([]swap{{ch, "[club-home]"}}, swaps...)
	}
	sort.SliceStable(swaps, func(i, j int) bool { return len(swaps[i].from) > len(swaps[j].from) })
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("USERNAME")
	}
	return func(line string) string {
		for _, s := range swaps {
			line = strings.ReplaceAll(line, s.from, s.to)
		}
		if len(user) >= 3 {
			line = strings.ReplaceAll(line, user, "[user]")
		}
		line = feedbackBearer.ReplaceAllString(line, "Bearer [redacted]")
		line = feedbackQuery.ReplaceAllString(line, "?[redacted]")
		line = feedbackToken.ReplaceAllString(line, "[redacted]")
		if utf8.RuneCountInString(line) > controlplane.FeedbackErrorLineMax {
			r := []rune(line)
			line = string(r[:controlplane.FeedbackErrorLineMax-1]) + "…"
		}
		return line
	}
}

func fitFeedback(d *controlplane.FeedbackDiagnostics, fb controlplane.FeedbackRequest) {
	for {
		fb.Diagnostics = d
		b, err := json.Marshal(fb)
		if err != nil || len(b) <= controlplane.FeedbackBodyMax-feedbackBodyHeadroom || len(d.Errors) == 0 {
			return
		}
		d.Errors = d.Errors[1:]
	}
}
