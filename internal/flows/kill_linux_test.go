package flows_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"golang.org/x/sys/unix"
)

const (
	altScreenOn  = "\x1b[?1049h"
	altScreenOff = "\x1b[?1049l"
	cursorOff    = "\x1b[?25l"
	cursorOn     = "\x1b[?25h"
)

func (c *terminal) signal(sig syscall.Signal) {
	c.t.Helper()
	if err := c.cmd.Process.Signal(sig); err != nil {
		c.t.Fatal(err)
	}
}

func (c *terminal) showsConsole() {
	c.t.Helper()
	waitFor(c.t, "the console", time.Minute, func() bool { return strings.Contains(c.output(), altScreenOn) })
}

// ended fails unless club exits promptly and cleanly, gives the terminal back
// as it found it, and leaves no process of its own behind.
func (c *terminal) ended(m *machine) {
	c.t.Helper()
	waitFor(c.t, "club to exit", 15*time.Second, c.exited)
	if c.err != nil {
		c.t.Errorf("club exited with %v, want a clean exit", c.err)
	}
	out := c.output()
	if strings.LastIndex(out, altScreenOff) < strings.LastIndex(out, altScreenOn) {
		c.t.Error("club left the terminal on its own screen")
	}
	if strings.LastIndex(out, cursorOn) < strings.LastIndex(out, cursorOff) {
		c.t.Error("club left the cursor hidden")
	}
	if strings.Contains(plainText(out), "program was killed") {
		c.t.Error("club reported being stopped as an error")
	}
	mode, err := unix.IoctlGetTermios(int(c.master.Fd()), unix.TCGETS)
	if err != nil {
		c.t.Fatal(err)
	}
	if mode.Lflag&unix.ICANON == 0 || mode.Lflag&unix.ECHO == 0 {
		c.t.Error("club left the terminal in raw mode")
	}
	if left := processesOf(m); len(left) > 0 {
		c.t.Errorf("club exited, but these still run:\n%s", strings.Join(left, "\n"))
	}
}

func processesOf(m *machine) []string {
	var out []string
	pids, _ := filepath.Glob("/proc/[0-9]*")
	for _, p := range pids {
		env, _ := os.ReadFile(filepath.Join(p, "environ"))
		cwd, _ := os.Readlink(filepath.Join(p, "cwd"))
		raw, _ := os.ReadFile(filepath.Join(p, "cmdline"))
		if len(raw) == 0 {
			continue // already dead, waiting to be reaped
		}
		args := strings.ReplaceAll(string(raw), "\x00", " ")
		if strings.Contains(string(env), m.home) || strings.HasPrefix(cwd, m.home) || strings.Contains(args, m.home) {
			out = append(out, fmt.Sprintf("pid %s in %s: %s", filepath.Base(p), cwd, args))
		}
	}
	return out
}

// repoWithSite is a project whose dev server the host's club starts.
func repoWithSite(t *testing.T) string {
	t.Helper()
	run, _ := json.Marshal(map[string]string{"dev": devServeEnv + "=1 '" + os.Args[0] + "'"})
	return newRepo(t, map[string]string{"index.html": "x\n", ".club/run.json": string(run)})
}

var siteLine = regexp.MustCompile(`site +http://`)

func (c *terminal) showsTheSite() {
	c.t.Helper()
	waitFor(c.t, "the console to show the site", time.Minute, func() bool {
		if c.exited() {
			c.t.Fatalf("club exited (%v) before showing the site", c.err)
		}
		return siteLine.MatchString(plainText(c.output()))
	})
}

func inSession(cp *fakecontrol.Server, pin, name string) bool {
	s, _ := cp.Session(pin)
	for _, m := range s.Members {
		if m.Name == name && m.State == controlplane.MemberAdmitted {
			return true
		}
	}
	return false
}

// quitConsole waits for the question. Two keys that reach club in one read count
// as one key that it doesn't know.
func (c *terminal) quitConsole(key string) {
	c.t.Helper()
	c.press(key)
	c.shows("[y/N]")
	c.press("y")
}

var waysToStop = map[string]func(c *terminal, m *machine, pin string){
	"SIGTERM": func(c *terminal, _ *machine, _ string) { c.signal(syscall.SIGTERM) },
	"SIGINT":  func(c *terminal, _ *machine, _ string) { c.signal(syscall.SIGINT) },
	"club leave": func(c *terminal, m *machine, pin string) {
		if out, err := m.club(m.home, "leave", "--pin", pin); err != nil {
			c.t.Errorf("club leave: %v\n%s", err, out)
		}
	},
	"q":      func(c *terminal, _ *machine, _ string) { c.quitConsole("q") },
	"ctrl-c": func(c *terminal, _ *machine, _ string) { c.quitConsole("\x03") },
}

func TestAClubShowingItsConsoleCanBeStopped(t *testing.T) {
	t.Parallel()
	for how, stop := range waysToStop {
		t.Run("the host by "+how, func(t *testing.T) {
			t.Parallel()
			cp := fakecontrol.Start(t)
			host := asAPerson(newMachine(t, cp, "host"))
			withShell(host)
			c := host.terminal(repoWithSite(t), "share", "--yes")
			pin := c.pin(cp)
			c.showsTheSite()
			if running := processesOf(host); len(running) < 2 {
				t.Fatalf("want club and its dev server running, found %q", running)
			}
			stop(c, host, pin)
			c.ended(host)
			if inSession(cp, pin, "host") {
				t.Error("club stopped without leaving the session")
			}
			if !strings.Contains(plainText(c.output()), "left "+pin) {
				t.Error("club didn't say it left the session")
			}
		})
		t.Run("a member by "+how, func(t *testing.T) {
			t.Parallel()
			cp := fakecontrol.Start(t)
			host, ana := newMachine(t, cp, "host"), asAPerson(newMachine(t, cp, "ana"))
			pin, _ := share(t, host, newRepo(t, map[string]string{"index.html": "x\n"}))
			c := ana.terminal(ana.home, "join", pin, "--name", "ana")
			waitFor(t, "ana's knock", time.Minute, func() bool { return cp.PendingID(pin, "ana") != "" })
			host.mustClub(host.home, "members", "accept", cp.PendingID(pin, "ana"), "--pin", pin)
			c.showsConsole()
			stop(c, ana, pin)
			c.ended(ana)
			if inSession(cp, pin, "ana") {
				t.Error("club stopped without leaving the session")
			}
			if !strings.Contains(plainText(c.output()), "left "+pin) {
				t.Error("club didn't say it left the session")
			}
		})
	}
}

func TestKillingClubAtAQuestionStartsNothing(t *testing.T) {
	t.Parallel()
	for name, sig := range map[string]syscall.Signal{"SIGTERM": syscall.SIGTERM, "SIGINT": syscall.SIGINT} {
		t.Run("the start form, "+name, func(t *testing.T) {
			t.Parallel()
			m := asAPerson(newMachine(t, fakecontrol.Start(t), "host"))
			c := m.terminal(newRepo(t, map[string]string{"index.js": "x\n"}))
			c.options()
			c.signal(sig)
			c.ended(m)
			if !strings.Contains(plainText(c.output()), "nothing was started") {
				t.Error("club didn't say that nothing was started")
			}
			if found, _ := filepath.Glob(filepath.Join(m.home, "sessions", "*")); len(found) > 0 {
				t.Errorf("club started %q", found)
			}
		})
		t.Run("the join form, "+name, func(t *testing.T) {
			t.Parallel()
			m := asAPerson(newMachine(t, fakecontrol.Start(t), "host"))
			c := m.terminal(m.home, "join")
			c.shows("join session")
			c.press("kx7m2p")
			c.signal(sig)
			c.ended(m)
			if !strings.Contains(plainText(c.output()), "nothing was joined") {
				t.Error("club didn't say that nothing was joined")
			}
		})
	}
}

func TestEndingASessionStopsAClubShowingItsConsole(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host := asAPerson(newMachine(t, cp, "host"))
	withShell(host)
	c := host.terminal(repoWithSite(t), "share", "--yes")
	pin := c.pin(cp)
	c.showsTheSite()
	host.mustClub(host.home, "end", "--yes", "--pin", pin)
	c.ended(host)
}

func TestKillingClubWhileItsSessionStartsLeavesThatSession(t *testing.T) {
	t.Parallel()
	for _, after := range []time.Duration{0, 150, 300, 450, 600, 1000, 2000} {
		after *= time.Millisecond
		t.Run(after.String(), func(t *testing.T) {
			t.Parallel()
			cp := fakecontrol.Start(t)
			host := asAPerson(newMachine(t, cp, "host"))
			c := host.terminal(newRepo(t, map[string]string{"index.html": "x\n"}), "share", "--yes")
			c.showsConsole()
			time.Sleep(after) // each one stops a different step of the start
			c.signal(syscall.SIGTERM)
			c.ended(host)
			dirs, _ := filepath.Glob(filepath.Join(host.home, "sessions", "*"))
			for _, d := range dirs {
				if inSession(cp, filepath.Base(d), "host") {
					t.Errorf("club stopped without leaving %s", filepath.Base(d))
				}
			}
		})
	}
}

func TestKillingClubAtTheCommitQuestionCommitsNothing(t *testing.T) {
	t.Parallel()
	m := asAPerson(newMachine(t, fakecontrol.Start(t), "host"))
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "index.js"), "x\n")
	c := m.terminal(repo)
	c.options()
	c.press(toStart, keyEnter)
	c.shows("Commit and start? [Y/n]")
	c.signal(syscall.SIGTERM)
	waitFor(t, "club to exit", 15*time.Second, c.exited)
	if sbGit.Run(context.Background(), repo, "rev-parse", "-q", "--verify", "HEAD") == nil {
		t.Error("club committed the folder after it was killed")
	}
}
