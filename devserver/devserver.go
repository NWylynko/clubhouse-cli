package devserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/sandbox"
)

type Stream string

const (
	StreamStdout Stream = "stdout"
	StreamStderr Stream = "stderr"
	StreamClub   Stream = "club"
)

type Phase string

const (
	PhaseInstall Phase = "install"
	PhaseDev     Phase = "dev"
)

type tag struct {
	stream Stream
	phase  Phase
}

type record struct {
	tag  tag
	text string
	open bool
}

const logSubscriberQueue = 8

var TestSubscribeQueueSize int

type LogBuffer struct {
	mu   sync.Mutex
	recs []record
	open map[tag]int
	base int64
	subs []*logSubscriber
}

type logSubscriber struct {
	ch     chan LogPage
	cursor int64
	stream Stream
	phase  Phase
	missed int64
}

type LogSubscriber struct {
	C     <-chan LogPage
	close func()
}

func (s *LogSubscriber) Close() {
	if s != nil && s.close != nil {
		s.close()
	}
}

func (l *LogBuffer) Write(p []byte) (int, error) {
	l.write(tag{StreamClub, PhaseDev}, p)
	return len(p), nil
}

func (l *LogBuffer) Writer(stream Stream, phase Phase) io.Writer {
	return &tagWriter{buf: l, tag: tag{stream, phase}}
}

func (l *LogBuffer) WriteLine(stream Stream, phase Phase, text string) {
	l.write(tag{stream, phase}, []byte(strings.TrimSuffix(text, "\n")+"\n"))
}

type tagWriter struct {
	buf *LogBuffer
	tag tag
}

func (w *tagWriter) Write(p []byte) (int, error) {
	w.buf.write(w.tag, p)
	return len(p), nil
}

func (l *LogBuffer) write(t tag, p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer l.notifySubs()
	if l.open == nil {
		l.open = map[tag]int{}
	}
	s := string(p)
	for {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			if s != "" {
				l.appendOpen(t, s)
			}
			return
		}
		l.appendOpen(t, s[:i])
		if idx, ok := l.open[t]; ok {
			l.recs[idx].open = false
			delete(l.open, t)
		}
		s = s[i+1:]
	}
}

func (l *LogBuffer) appendOpen(t tag, s string) {
	if idx, ok := l.open[t]; ok {
		l.recs[idx].text += s
		return
	}
	l.recs = append(l.recs, record{tag: t, text: s, open: true})
	l.open[t] = len(l.recs) - 1
}

func (l *LogBuffer) render(match func(tag) bool) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var b strings.Builder
	for _, r := range l.recs {
		if match != nil && !match(r.tag) {
			continue
		}
		b.WriteString(r.text)
		if !r.open {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (l *LogBuffer) String() string { return l.render(nil) }

func (l *LogBuffer) Select(stream Stream, phase Phase) string {
	return l.render(func(t tag) bool {
		return (stream == "" || t.stream == stream) && (phase == "" || t.phase == phase)
	})
}

func (l *LogBuffer) Watchable() string { return l.Select(StreamStderr, PhaseDev) }

type Line struct {
	Seq    int64  `json:"seq"`
	Stream Stream `json:"stream,omitempty"`
	Phase  Phase  `json:"phase,omitempty"`
	Text   string `json:"text"`
}

type LogPage struct {
	Lines  []Line `json:"lines"`
	Cursor int64  `json:"cursor"`
	Missed int64  `json:"missed,omitempty"`
}

func (l *LogBuffer) Since(cursor int64, stream Stream, phase Phase) ([]Line, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sinceLocked(cursor, stream, phase)
}

func (l *LogBuffer) sinceLocked(cursor int64, stream Stream, phase Phase) ([]Line, int64) {
	next := cursor
	var out []Line
	for i, r := range l.recs {
		seq := l.base + int64(i) + 1
		if seq <= cursor {
			continue
		}
		if (stream == "" || r.tag.stream == stream) && (phase == "" || r.tag.phase == phase) {
			out = append(out, Line{Seq: seq, Stream: r.tag.stream, Phase: r.tag.phase, Text: r.text})
		}
		if !r.open {
			next = seq
		}
	}
	return out, next
}

func (l *LogBuffer) Subscribe(cursor int64, stream Stream, phase Phase) *LogSubscriber {
	q := logSubscriberQueue
	if TestSubscribeQueueSize > 0 {
		q = TestSubscribeQueueSize
	}
	ch := make(chan LogPage, q)
	sub := &logSubscriber{ch: ch, cursor: cursor, stream: stream, phase: phase}
	l.mu.Lock()
	lines, next := l.sinceLocked(cursor, stream, phase)
	l.subs = append(l.subs, sub)
	l.mu.Unlock()
	if sub.deliver(LogPage{Lines: lines, Cursor: next}) {
		sub.cursor = next
	}
	return &LogSubscriber{C: ch, close: func() { l.unsubscribe(sub) }}
}

func (l *LogBuffer) unsubscribe(sub *logSubscriber) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, s := range l.subs {
		if s == sub {
			l.subs = append(l.subs[:i], l.subs[i+1:]...)
			lines, next := l.sinceLocked(sub.cursor, sub.stream, sub.phase)
			if len(lines) > 0 {
				page := LogPage{Lines: lines, Cursor: next}
				if sub.missed > 0 {
					page.Missed = sub.missed
					sub.missed = 0
				}
				sub.ch <- page
			} else {
				sub.flushPending()
			}
			close(sub.ch)
			return
		}
	}
}

func (sub *logSubscriber) deliver(page LogPage) bool {
	if sub.missed > 0 {
		page.Missed = sub.missed
		sub.missed = 0
	}
	if len(page.Lines) == 0 && page.Missed == 0 {
		return true
	}
	select {
	case sub.ch <- page:
		return true
	default:
		sub.missed += int64(len(page.Lines))
		if page.Missed > 0 {
			sub.missed += page.Missed
		}
		sub.flushMissed()
		return false
	}
}

func (sub *logSubscriber) flushMissed() {
	if sub.missed == 0 {
		return
	}
	select {
	case sub.ch <- LogPage{Missed: sub.missed}:
		sub.missed = 0
	default:
	}
}

func (sub *logSubscriber) flushPending() {
	if sub.missed > 0 {
		sub.ch <- LogPage{Missed: sub.missed}
		sub.missed = 0
	}
}

func (l *LogBuffer) notifySubs() {
	for _, sub := range l.subs {
		sub.flushMissed()
		lines, next := l.sinceLocked(sub.cursor, sub.stream, sub.phase)
		if len(lines) == 0 {
			continue
		}
		if sub.deliver(LogPage{Lines: lines, Cursor: next}) {
			sub.cursor = next
		}
	}
}

func (l *LogBuffer) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.base += int64(len(l.recs))
	l.recs = nil
	l.open = nil
	l.notifySubs()
}

func (l *LogBuffer) Tail(n int) string {
	if n <= 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(l.String(), "\n"), "\n")
	var keep []string
	for i := len(lines) - 1; i >= 0 && len(keep) < n; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			keep = append([]string{lines[i]}, keep...)
		}
	}
	return strings.Join(keep, "\n")
}

type Supervisor struct {
	WorkDir   string
	Command   []string
	Logs      *LogBuffer
	FixedPort int
	Out       io.Writer
	OnStart   func(sandboxed bool)

	mu        sync.Mutex
	cmd       *exec.Cmd
	guard     *guarded
	cancel    context.CancelFunc
	running   bool
	stopping  bool
	exitErr   error
	startedAt time.Time
	exitedAt  time.Time
	done      chan struct{}

	shortExits int
	cleanExits int
	gaveUp     bool

	waitingForPort bool
	port           int
}

func (s *Supervisor) Port() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

func (s *Supervisor) fixedPort() int {
	if p := testPort(); p > 0 {
		return p
	}
	return s.FixedPort
}

func (s *Supervisor) choosePortLocked() (port int, wait bool, err error) {
	if fixed := s.fixedPort(); fixed > 0 {
		s.port = fixed
		return fixed, portAnswers(fixed), nil
	}
	if s.port > 0 && !portAnswers(s.port) {
		return s.port, false, nil
	}
	prev := s.port
	port, err = PickSessionPort()
	if err != nil {
		return 0, false, err
	}
	if prev > 0 {
		msg := fmt.Sprintf("port %d is taken on this machine by something else — the session's dev server moves to port %d", prev, port)
		s.Logs.WriteLine(StreamClub, PhaseDev, msg)
		devLog.Warnf("%s", msg)
	}
	s.port = port
	return port, false, nil
}

func (s *Supervisor) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Command) == 0 {
		return nil
	}
	if s.Logs == nil {
		s.Logs = &LogBuffer{}
	}
	port, wait, err := s.choosePortLocked()
	if err != nil {
		s.exitErr = err
		s.exitedAt = time.Now()
		s.done = closedChan()
		return err
	}
	if wait {
		if !s.waitingForPort {
			msg := fmt.Sprintf("port %d is already in use on this machine, so the dev server cannot start — "+
				"often a dev server left behind by a club that was killed. It starts here as soon as the port is free.", port)
			s.Logs.WriteLine(StreamClub, PhaseDev, msg)
			devLog.Warnf("%s", msg)
		}
		s.waitingForPort = true
		s.stopping = false
		return nil
	}
	if s.waitingForPort {
		devLog.Infof("port %d is free again — starting the dev server", port)
	}
	s.waitingForPort = false
	cctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	command := expandPort(s.Command, port)
	args, env, note := InSandbox(cctx, s.WorkDir, command, WithPortEnv(os.Environ(), port))
	if note != "" {
		s.Logs.WriteLine(StreamClub, PhaseDev, note)
		if s.Out != nil {
			fmt.Fprintln(s.Out, note)
		}
	}
	cmd := exec.CommandContext(cctx, args[0], args[1:]...)
	cmd.Dir = s.WorkDir
	cmd.Env = env
	cmd.Stdout = s.tee(s.Logs.Writer(StreamStdout, PhaseDev))
	cmd.Stderr = s.tee(s.Logs.Writer(StreamStderr, PhaseDev))
	s.startedAt = time.Now()
	fail := func(err error) error {
		cancel()
		s.cancel = nil
		s.exitErr = err
		s.exitedAt = time.Now()
		s.done = closedChan()
		return err
	}
	if cmd.Err != nil {
		return fail(cmd.Err)
	}
	if s.OnStart != nil {
		s.OnStart(!slices.Equal(args, command))
	}
	g, err := guardCommand(cmd, false)
	if err != nil {
		return fail(err)
	}
	cmd.Cancel = func() error {
		stopGroup(cmd.Process)
		return nil
	}
	cmd.WaitDelay = killGrace
	if err := cmd.Start(); err != nil {
		g.release()
		return fail(err)
	}
	g.started()
	s.cmd = cmd
	s.guard = g
	s.running = true
	s.stopping = false
	s.exitErr = nil
	s.exitedAt = time.Time{}
	done := make(chan struct{})
	s.done = done
	go s.reap(cmd, g, done)
	return nil
}

func (s *Supervisor) tee(w io.Writer) io.Writer {
	if s.Out == nil {
		return w
	}
	return io.MultiWriter(s.Out, w)
}

func (s *Supervisor) reap(cmd *exec.Cmd, g *guarded, done chan struct{}) {
	err := cmd.Wait()
	g.release()
	s.mu.Lock()
	s.running = false
	s.exitedAt = time.Now()
	if !s.stopping {
		s.exitErr = err
	}
	if s.cmd == cmd {
		s.cmd = nil
	}
	s.mu.Unlock()
	close(done)
}

func (s *Supervisor) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *Supervisor) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitErr
}

func (s *Supervisor) RanFor() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.startedAt.IsZero() {
		return 0
	}
	if s.exitedAt.IsZero() {
		return time.Since(s.startedAt)
	}
	return s.exitedAt.Sub(s.startedAt)
}

func (s *Supervisor) Done() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

func (s *Supervisor) Stop() error {
	s.mu.Lock()
	s.stopping = true
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	cmd, g, done := s.cmd, s.guard, s.done
	s.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	g.release()
	stopGroup(cmd.Process)
	go func() {
		select {
		case <-done:
		case <-time.After(killGrace):
		}
		killGroup(cmd.Process)
	}()
	return nil
}

func closedChan() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func (s *Supervisor) Reload(ctx context.Context) error {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	_ = s.Stop()
	if done != nil {
		select {
		case <-done:
		case <-time.After(killGrace + time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	port := s.Port()
	for deadline := time.Now().Add(releaseGrace); portAnswers(port) && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	return s.Start(ctx)
}

const releaseGrace = 2 * time.Second

var devLog = logx.New("dev")

func portAnswers(port int) bool { return LoopbackHost(port) != "" }

func LoopbackHost(port int) string {
	if port <= 0 {
		return ""
	}
	for _, host := range []string{"127.0.0.1", "::1"} {
		c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 200*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return host
		}
	}
	return ""
}

const (
	maxShortExits = 3
	shortRun      = 5 * time.Second
)

var ErrGaveUp = errors.New("dev server exited immediately too many times in a row")

const maxCleanExits = 2

var ErrFinishes = errors.New("dev command finishes on its own")

func (s *Supervisor) NeedsRestart() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Command) == 0 || s.running || s.stopping || s.gaveUp {
		return false
	}
	return s.waitingForPort || !s.startedAt.IsZero()
}

func (s *Supervisor) WaitingForPort() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.waitingForPort
}

func (s *Supervisor) Restart(ctx context.Context) error {
	s.mu.Lock()
	if s.gaveUp {
		s.mu.Unlock()
		if s.cleanExits >= maxCleanExits {
			return ErrFinishes
		}
		return ErrGaveUp
	}
	if s.waitingForPort {
		s.mu.Unlock()
		return s.Start(ctx)
	}
	if s.startedAt.IsZero() || s.exitedAt.IsZero() {
		s.mu.Unlock()
		return nil
	}
	if s.exitedAt.Sub(s.startedAt) < shortRun {
		s.shortExits++
		if s.exitErr == nil {
			s.cleanExits++
		} else {
			s.cleanExits = 0
		}
	} else {
		s.shortExits, s.cleanExits = 0, 0
	}
	if s.cleanExits >= maxCleanExits {
		s.gaveUp = true
		s.mu.Unlock()
		return ErrFinishes
	}
	if s.shortExits > maxShortExits {
		s.gaveUp = true
		s.mu.Unlock()
		return ErrGaveUp
	}
	s.mu.Unlock()
	return s.Start(ctx)
}

func (s *Supervisor) ShortExits() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shortExits
}

func (s *Supervisor) ClearGiveUp() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shortExits, s.cleanExits, s.gaveUp = 0, 0, false
}

var lockfiles = []string{
	"pnpm-lock.yaml",
	"package-lock.json",
	"yarn.lock",
	"bun.lockb",
	"bun.lock",
	"Cargo.lock",
	"go.sum",
	"requirements.txt",
	"uv.lock",
	"poetry.lock",
	"Gemfile.lock",
	"composer.lock",
}

func Install(ctx context.Context, workDir string, cmd []string, out io.Writer) error {
	if len(cmd) == 0 {
		cmd = DetectInstall(workDir)
	}
	if len(cmd) == 0 {
		return nil
	}
	if out == nil {
		out = io.Discard
	}
	var buf bytes.Buffer
	w := io.MultiWriter(out, &buf)
	if sandboxed, err := run(ctx, workDir, cmd, w); err != nil {
		if sandboxed && ctx.Err() == nil && commandFailed(err) {
			if hint := sandbox.HiddenLoginHint(cmd, os.Environ()); hint != "" {
				fmt.Fprintln(w, hint)
			}
		}
		return fmt.Errorf("install %q: %w\n%s", CommandText(cmd), err, buf.String())
	}
	return nil
}

func PostMergeInstall(ctx context.Context, workDir, oldHEAD, newHEAD string, installCmd []string, gitRun func(ctx context.Context, dir string, args ...string) (string, error), out io.Writer) error {
	changed := false
	for _, lf := range lockfiles {
		out, err := gitRun(ctx, workDir, "diff", "--name-only", oldHEAD, newHEAD, "--", lf)
		if err == nil && strings.TrimSpace(out) != "" {
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}
	return Install(ctx, workDir, installCmd, out)
}

// commandFailed is false when the command never ran: 125 is devrun.mjs saying
// srt can't sandbox, 126 and 127 are the shell not finding the tool.
func commandFailed(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && !slices.Contains([]int{125, 126, 127}, exit.ExitCode())
}

func Run(ctx context.Context, workDir string, args []string, out io.Writer) error {
	_, err := run(ctx, workDir, args, out)
	return err
}

func run(ctx context.Context, workDir string, command []string, out io.Writer) (sandboxed bool, err error) {
	if len(command) == 0 {
		return false, fmt.Errorf("run: no command")
	}
	args, env, note := InSandbox(ctx, workDir, command, os.Environ())
	sandboxed = !slices.Equal(args, command)
	if note != "" && out != nil {
		fmt.Fprintln(out, note)
	}
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Dir = workDir
	c.Env = env
	c.Stdout = out
	c.Stderr = out
	if c.Err != nil {
		return sandboxed, c.Err
	}
	g, err := guardCommand(c, true)
	if err != nil {
		return sandboxed, err
	}
	var cancelled time.Time
	c.Cancel = func() error {
		cancelled = time.Now()
		stopGroup(c.Process)
		return nil
	}
	c.WaitDelay = killGrace
	if err := c.Start(); err != nil {
		g.release()
		return sandboxed, err
	}
	g.started()
	err = c.Wait()
	g.release()
	if !cancelled.IsZero() {
		endGroup(c.Process, cancelled.Add(killGrace))
	}
	return sandboxed, err
}

const killGrace = 5 * time.Second
