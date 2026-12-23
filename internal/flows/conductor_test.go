package flows_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

func (m *machine) installLoggedInAgent() {
	m.t.Helper()
	bin := m.t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho '{\"loggedIn\": true}'\n"), 0o755); err != nil {
		m.t.Fatal(err)
	}
	m.env = append(m.env, "PATH="+bin)
}

func TestTheDaemonKeepsMergingAfterClubConductorOnceRanBesideIt(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	cp.UseRelay()
	b := &boxMove{t: t, cp: cp, host: newMachine(t, cp, "host"), ana: newMachine(t, cp, "ana")}
	b.ana.installLoggedInAgent()
	b.pin, _ = share(t, b.host, newRepo(t, map[string]string{"notes.txt": "hello\n"}))
	daemon := join(t, cp, b.host, b.ana, b.pin)
	waitFor(t, "ana's daemon to conduct", time.Minute, func() bool {
		return strings.Contains(daemon.output(), "conducting "+b.pin+" from this machine")
	})
	b.sync("before.txt")
	b.waitForMain(b.host, "before.txt")

	b.ana.mustClub(b.ana.work(b.pin), "conductor", "--once", "--pin", b.pin)

	b.sync("after.txt")
	waitFor(t, "ana's daemon to merge after.txt", 30*time.Second, func() bool { return b.has(b.host, "main", "after.txt") })

	scratch := filepath.Join(b.ana.home, "sessions", b.pin, ".scratch")
	if left, _ := filepath.Glob(filepath.Join(scratch, "conductor-*")); len(left) != 0 {
		t.Errorf("club conductor --once left its checkout behind: %v", left)
	}
}

func TestClubConductorRemovesTheCheckoutOfAKilledOneAndNotOfARunningOne(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	cp.UseRelay()
	host := newMachine(t, cp, "host")
	pin, _ := share(t, host, newRepo(t, map[string]string{"notes.txt": "hello\n"}))
	checkouts := func() []string {
		found, _ := filepath.Glob(filepath.Join(host.home, "sessions", pin, ".scratch", "conductor-*"))
		return found
	}
	conduct := func() *daemon {
		d := host.start(host.home, "conductor", "--pin", pin)
		waitFor(t, "club conductor to run", time.Minute, func() bool {
			if d.exited() {
				t.Fatalf("club conductor exited: %v\n%s", d.err, d.output())
			}
			return strings.Contains(d.output(), "conductor running")
		})
		return d
	}

	running := conduct()
	ofRunning := checkouts()
	killed := conduct()
	if err := killed.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the killed conductor to be gone", 30*time.Second, killed.exited)
	if n := len(checkouts()); n != 2 {
		t.Fatalf("%d checkouts after the kill, want the running one's and the killed one's: this proves nothing", n)
	}

	host.mustClub(host.home, "conductor", "--once", "--pin", pin)

	if left := checkouts(); !slices.Equal(left, ofRunning) {
		t.Errorf("checkouts left %v, want only the running conductor's %v", left, ofRunning)
	}
	if running.exited() {
		t.Errorf("the running conductor stopped: %v", running.err)
	}
}
