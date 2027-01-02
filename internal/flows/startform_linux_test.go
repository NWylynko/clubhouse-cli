package flows_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"golang.org/x/sys/unix"
)

const (
	optShare = "Share this repo"
	optNew   = "Start a new session"
	optJoin  = "Join a live session"

	keyDown     = "\x1b[B"
	keyLeft     = "\x1b[D"
	keyEnter    = "\r"
	keyEsc      = "\x1b"
	keyWordLeft = "\x1b[1;5D"
	toStart     = "\t\t\t\t\t\t\t\t\t\t\t\t"
)

func openPTY(t *testing.T) (master, tty *os.File) {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	master = os.NewFile(uintptr(fd), "/dev/ptmx")
	t.Cleanup(func() { _ = master.Close() })
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 50, Col: 160}); err != nil {
		t.Fatal(err)
	}
	tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return master, tty
}

type terminal struct {
	*daemon
	t      *testing.T
	master *os.File
}

func onTerminal(t *testing.T, cmd *exec.Cmd, stop context.CancelFunc) *terminal {
	t.Helper()
	master, tty := openPTY(t)
	d := &daemon{cmd: cmd, done: make(chan struct{})}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	_ = tty.Close()
	allRead := make(chan struct{})
	go func() {
		defer close(allRead)
		buf := make([]byte, 32<<10)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				_, _ = d.Write(buf[:n])
				if bytes.Contains(buf[:n], []byte("\x1b[6n")) {
					_, _ = master.WriteString("\x1b[1;1R")
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		d.err = cmd.Wait()
		<-allRead
		close(d.done)
	}()
	t.Cleanup(func() {
		defer stop()
		_ = master.Close()
		select {
		case <-d.done:
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			<-d.done
			t.Errorf("club still ran 20s after its terminal closed")
		}
		if t.Failed() {
			t.Logf("the terminal showed:\n%s", plainText(d.output()))
		}
	})
	return &terminal{daemon: d, t: t, master: master}
}

func (m *machine) terminal(dir string, args ...string) *terminal {
	m.t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	return onTerminal(m.t, m.command(ctx, dir, args...), stop)
}

func (m *machine) npx(dir string, args ...string) *terminal {
	m.t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	return onTerminal(m.t, m.npxCommand(ctx, dir, args...), stop)
}

func (m *machine) npxCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	m.t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		m.t.Skip("no node on PATH")
	}
	const tag = "v9.9.9"
	body, err := os.ReadFile(os.Args[0])
	if err != nil {
		m.t.Fatal(err)
	}
	bin := filepath.Join(m.home, "npm", tag, "club")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(bin, body, 0o755); err != nil {
		m.t.Fatal(err)
	}
	writeFile(m.t, bin+".sha256", fmt.Sprintf("%x\n", sha256.Sum256(body)))
	wrapper, err := filepath.Abs("../../npm/bin/clubhouse.js")
	if err != nil {
		m.t.Fatal(err)
	}
	cmd := m.command(ctx, dir, args...)
	cmd.Path, cmd.Args = node, append([]string{node, wrapper}, args...)
	cmd.Env = append(cmd.Env, "CLUB_VERSION="+tag, "npm_command=exec")
	return cmd
}

func asAPerson(m *machine) *machine {
	for _, name := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_SANDBOX", "CODEX_SANDBOX_NETWORK_DISABLED",
		"CODEX_THREAD_ID", "CURSOR_AGENT", "CURSOR_TRACE_ID", "GEMINI_CLI", "OPENCODE", "AIDER_MODEL", "CI"} {
		m.env = append(m.env, name+"=")
	}
	m.env = append(m.env, "TERM=xterm-256color", "USER="+m.name, "LOGNAME="+m.name, "GITHUB_TOKEN=", "GH_TOKEN=")
	return m
}

func (m *machine) userHome() string {
	home := ""
	for _, kv := range m.env {
		if v, ok := strings.CutPrefix(kv, "HOME="); ok {
			home = v
		}
	}
	return home
}

var escapes = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]|\r")

func plainText(s string) string { return escapes.ReplaceAllString(s, "") }

func (c *terminal) shows(text string) {
	c.t.Helper()
	waitFor(c.t, fmt.Sprintf("the terminal to show %q", text), time.Minute, func() bool {
		if strings.Contains(plainText(c.output()), text) {
			return true
		}
		if c.exited() {
			c.t.Fatalf("club exited (%v) before showing %q", c.err, text)
		}
		return false
	})
}

func (c *terminal) press(keys ...string) {
	c.t.Helper()
	for _, k := range keys {
		if _, err := c.master.WriteString(k); err != nil {
			c.t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (c *terminal) options() []string {
	c.t.Helper()
	c.shows("esc to quit")
	var got []string
	for _, o := range []string{optShare, optNew, optJoin} {
		if strings.Contains(plainText(c.output()), o) {
			got = append(got, o)
		}
	}
	return got
}

func (c *terminal) quit() {
	c.t.Helper()
	c.press(keyEsc)
	waitFor(c.t, "esc to close the form", 20*time.Second, c.exited)
	if !strings.Contains(plainText(c.output()), "nothing was started") {
		c.t.Error("esc did not say that nothing was started")
	}
}

func (c *terminal) pin(cp *fakecontrol.Server) string {
	c.t.Helper()
	found := ""
	waitFor(c.t, "a live session", time.Minute, func() bool {
		for _, m := range regexp.MustCompile(`\b[a-z0-9]{6}\b`).FindAllString(plainText(c.output()), -1) {
			if s, ok := cp.Session(m); ok && s.Endpoints != nil && gitURL(cp, m) != "" {
				found = m
			}
		}
		if found == "" && c.exited() {
			c.t.Fatalf("club exited (%v) before a session was live", c.err)
		}
		return found != ""
	})
	return found
}

func sharedFile(t *testing.T, cp *fakecontrol.Server, pin, file string) string {
	t.Helper()
	dir := newRepo(t, map[string]string{"unrelated": "x"})
	waitFor(t, "main of "+pin, time.Minute, func() bool {
		return sbGit.Run(context.Background(), dir, "fetch", "-q", gitURL(cp, pin), "+refs/heads/main:refs/remotes/flows/main") == nil
	})
	got, _ := sbGit.Output(context.Background(), dir, "show", "refs/remotes/flows/main:"+file)
	return got
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	id := sbGit.Identity{Name: "owner", Email: "owner@example.invalid"}
	if err := (&sbGit.Cmd{Dir: dir, Env: id.EnvVars()}).Run(context.Background(), args...); err != nil {
		t.Fatal(err)
	}
}

func bigFolder(t *testing.T, dir string) []string {
	t.Helper()
	var dirs []string
	for i := range 200 {
		d := filepath.Join(dir, fmt.Sprintf("d%03d", i))
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, d)
		for j := range 250 {
			if err := os.WriteFile(filepath.Join(d, fmt.Sprint(j)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dirs
}

func TestTheFormOpensInAVeryLargeFolderWithoutWalkingIt(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	m := asAPerson(newMachine(t, cp, "host"))
	plain, repo := t.TempDir(), newRepo(t, map[string]string{"index.js": "x\n"})
	for name, dir := range map[string]string{"no repo": plain, "repo": repo, "home folder": m.userHome()} {
		folders := bigFolder(t, dir)
		for how, command := range map[string]func(context.Context, string, ...string) *exec.Cmd{"club": m.command, "npx": m.npxCommand} {
			t.Run(name+" "+how, func(t *testing.T) {
				trace := traceOpens(t)
				ctx, stop := context.WithCancel(context.Background())
				c := onTerminal(t, trace.of(command(ctx, dir)), stop)
				c.options()
				if trace.openedAny(folders) {
					t.Error("the folder was walked before the form appeared")
				}
				c.quit()
			})
		}
		if name == "no repo" {
			trace := traceOpens(t)
			out, _ := trace.of(m.command(t.Context(), dir, "share", "--agent")).CombinedOutput()
			if !trace.openedAny(folders) {
				t.Fatalf("club share counts the files, so the trace should have seen it walk:\n%s", out)
			}
		}
	}
}

func TestClubShareRefusesTheHomeFolderBeforeWalkingIt(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	for name, prepare := range map[string]func(home string){
		"plain":                  func(string) {},
		"a repo with no commits": func(home string) { gitIn(t, home, "init", "-q") },
	} {
		t.Run(name, func(t *testing.T) {
			m := asAPerson(newMachine(t, cp, "host"))
			home := m.userHome()
			sub := filepath.Join(home, "stuff")
			writeFile(t, filepath.Join(sub, "a.txt"), "a\n")
			prepare(home)
			for _, args := range [][]string{{"share"}, {"share", "--agent"}, {"share", "--yes"}} {
				trace := traceOpens(t)
				raw, err := trace.of(m.command(t.Context(), home, args...)).CombinedOutput()
				out := string(raw)
				if err == nil || !strings.Contains(out, "home folder") {
					t.Errorf("club %v in the home folder: err %v, want a refusal\n%s", args, err, out)
				}
				if trace.openedAny([]string{sub}) {
					t.Errorf("club %v walked the home folder", args)
				}
			}
		})
	}
}

func TestTheFormOffersToShareOnlyWhereThereIsAProjectRepo(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	three, two := []string{optShare, optNew, optJoin}, []string{optNew, optJoin}
	files := map[string]string{"index.js": "x\n", "src/a.js": "a\n"}
	cases := []struct {
		name string
		dir  func(t *testing.T, m *machine) string
		args []string
		want []string
	}{
		{"a repo", func(t *testing.T, _ *machine) string { return newRepo(t, files) }, nil, three},
		{"a subfolder of a repo", func(t *testing.T, _ *machine) string { return filepath.Join(newRepo(t, files), "src") }, nil, three},
		{"a repo with no commits", func(t *testing.T, _ *machine) string {
			dir := t.TempDir()
			gitIn(t, dir, "init", "-q")
			return dir
		}, nil, three},
		{"a plain folder", func(t *testing.T, _ *machine) string { return t.TempDir() }, nil, two},
		{"a bare repo", func(t *testing.T, _ *machine) string {
			dir := t.TempDir()
			gitIn(t, dir, "init", "-q", "--bare")
			return dir
		}, nil, two},
		{"the home folder", func(_ *testing.T, m *machine) string { return m.userHome() }, nil, two},
		{"a home folder that is a repo", func(t *testing.T, m *machine) string {
			gitIn(t, m.userHome(), "init", "-q")
			gitIn(t, m.userHome(), "commit", "-q", "--allow-empty", "-m", "dotfiles")
			return m.userHome()
		}, nil, two},
		{"a plain folder in a home folder that is a repo", func(t *testing.T, m *machine) string {
			gitIn(t, m.userHome(), "init", "-q")
			dir := filepath.Join(m.userHome(), "notes")
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			return dir
		}, nil, two},
		{"a home folder inside a repo", func(t *testing.T, m *machine) string {
			home := filepath.Join(newRepo(t, files), "src")
			m.env = append(m.env, "HOME="+home)
			return home
		}, nil, two},
		{"a repo, with a flag for a new app", func(t *testing.T, _ *machine) string { return newRepo(t, files) },
			[]string{"--prompt", "a todo app"}, two},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := asAPerson(newMachine(t, cp, "host"))
			c := m.terminal(tc.dir(t, m), tc.args...)
			if got := c.options(); strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("the form offers %q, want %q", got, tc.want)
			}
			c.quit()
		})
	}
}

func TestNpxOpensTheSameFormAsClub(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	holdHealth(t, cp)
	m := asAPerson(newMachine(t, cp, "host"))
	repo := newRepo(t, map[string]string{"index.js": "x\n"})
	screen := func(c *terminal) string {
		c.options()
		c.quit()
		out := plainText(c.output())
		out = out[strings.Index(out, "▄████"):]
		return out[:strings.Index(out, "esc to quit")]
	}
	for name, dir := range map[string]string{"repo": repo, "plain folder": t.TempDir()} {
		if club, npx := screen(m.terminal(dir)), screen(m.npx(dir)); club != npx {
			t.Errorf("%s: npx and club differ\nclub:\n%s\nnpx:\n%s", name, club, npx)
		}
	}
}

func TestNpxWithFlagsStillSharesWithoutTheForm(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	m := asAPerson(newMachine(t, cp, "host"))
	c := m.npx(newRepo(t, map[string]string{"index.js": "x\n"}), "--yes")
	c.shows("sharing main · 1 file")
	c.pin(cp)
	if strings.Contains(plainText(c.output()), "Helper Agents") {
		t.Error("npx clubhouse.sh --yes opened the form")
	}
}

func TestSharingFromTheFormSharesTheRepoAndAsksNothingMore(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host := asAPerson(newMachine(t, cp, "host"))
	repo := newRepo(t, map[string]string{"index.js": "main\n"})
	gitIn(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, filepath.Join(repo, "index.js"), "feature\n")
	gitIn(t, repo, "commit", "-q", "-am", "feature")
	writeFile(t, filepath.Join(repo, ".env"), "KEY=1\n")

	c := host.terminal(repo)
	c.shows("Share this repo (" + filepath.Base(repo) + ")")
	c.shows("Branch                  feature")
	c.press(toStart, keyEnter)
	c.shows("sharing feature · 1 file · left out: .env")
	pin := c.pin(cp)
	if out := plainText(c.output()); strings.Contains(out, "[Y/n]") {
		t.Error("sharing from the form asked again")
	}
	if sharedFile(t, cp, pin, "index.js") != "feature\n" {
		t.Error("the session doesn't have the branch that was checked out")
	}
	if sharedFile(t, cp, pin, ".env") != "" {
		t.Error(".env was shared")
	}
}

func TestSharingFromTheFormNeverPushesToTheReposOrigin(t *testing.T) {
	t.Parallel()
	cp, remote := fakecontrol.Start(t), gittest.StartHTTPSRemote(t, backupToken)
	host := asAPerson(machineWithToken(t, cp))
	host.env = append(host.env, "GITHUB_TOKEN="+backupToken)
	repo := newRepo(t, map[string]string{"index.js": "1\n"})
	ownerGit(t, repo, "push", "-q", remote.Bare, "main")
	ownerGit(t, repo, "remote", "add", "origin", remote.URL)
	before := ownerGit(t, remote.Bare, "for-each-ref")

	c := host.terminal(repo)
	c.shows("[ share this repo ]")
	c.press(toStart, keyEnter)
	pin := c.pin(cp)
	time.Sleep(2 * time.Second)
	sess, _ := cp.Session(pin)
	if ep, ok := sess.Endpoints[controlplane.EndpointMirror]; ok {
		t.Errorf("the session was given %s as its GitHub backup", ep.URL)
	}
	if after := ownerGit(t, remote.Bare, "for-each-ref"); after != before {
		t.Errorf("origin changed\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestSharingARepoWithNoCommitsAsksBeforeCommitting(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host := asAPerson(newMachine(t, cp, "host"))
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "index.js"), "x\n")
	writeFile(t, filepath.Join(repo, ".env"), "KEY=1\n")
	head := func() bool {
		return sbGit.Run(context.Background(), repo, "rev-parse", "-q", "--verify", "HEAD") == nil
	}

	c := host.terminal(repo)
	c.options()
	c.press(toStart, keyEnter)
	c.shows("Commit and start? [Y/n]")
	c.press("n" + keyEnter)
	c.shows("nothing was started")
	waitFor(t, "club to exit", 20*time.Second, c.exited)
	if head() {
		t.Fatal("n still made a commit")
	}

	c = host.terminal(repo)
	c.options()
	c.press(toStart, keyEnter)
	c.shows("Commit and start? [Y/n]")
	c.press(keyEnter)
	pin := c.pin(cp)
	if sharedFile(t, cp, pin, "index.js") != "x\n" {
		t.Error("the first commit was not shared")
	}
	if sharedFile(t, cp, pin, ".env") != "" {
		t.Error(".env was committed and shared")
	}
}

func TestStartingANewSessionInARepoLeavesTheRepoOut(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host := asAPerson(newMachine(t, cp, "host"))
	repo := newRepo(t, map[string]string{"index.js": "mine\n"})
	c := host.terminal(repo)
	c.options()
	c.press(keyDown)
	c.shows("[ start session ]")
	c.shows("Cloud dev containers are off, so this session runs on your laptops.")
	c.press(toStart, keyEnter)
	pin := c.pin(cp)
	if sharedFile(t, cp, pin, "index.js") != "" {
		t.Error("a new session in a new repo carried the folder's files")
	}
}

func TestJoiningFromTheFormKnocksOnThatSession(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), asAPerson(newMachine(t, cp, "ana"))
	repo := newRepo(t, map[string]string{"index.js": "x\n"})
	pin, _ := share(t, host, repo)
	c := ana.terminal(repo)
	c.options()
	c.press(keyDown, keyDown)
	c.shows("[ join session ]")
	c.press(keyEnter, pin, keyEnter)
	waitFor(t, "a knock on "+pin, time.Minute, func() bool { return cp.PendingID(pin, "ana") != "" })
}
