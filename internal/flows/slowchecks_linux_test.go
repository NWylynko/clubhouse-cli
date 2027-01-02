package flows_test

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

// heldAgent is an agent CLI that answers each login question only when told to.
type heldAgent struct {
	t     *testing.T
	gate  string
	calls string
}

func (m *machine) heldAgent(name, answer string) *heldAgent {
	m.t.Helper()
	dir, bin := m.t.TempDir(), m.t.TempDir()
	a := &heldAgent{t: m.t, gate: filepath.Join(dir, "gate"), calls: filepath.Join(dir, "calls")}
	if err := syscall.Mkfifo(a.gate, 0o600); err != nil {
		m.t.Fatal(err)
	}
	writeFile(m.t, a.calls, "")
	writeFile(m.t, filepath.Join(bin, name), "#!/bin/sh\necho \"$*\" >> '"+a.calls+"'\n[ -e '"+a.gate+".open' ] || read -r go < '"+a.gate+"'\n"+answer+"\n")
	if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
		m.t.Fatal(err)
	}
	path := ""
	for _, kv := range m.env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	m.env = append(m.env, "PATH="+path+":"+bin)
	return a
}

func (a *heldAgent) asked() int {
	a.t.Helper()
	b, err := os.ReadFile(a.calls)
	if err != nil {
		a.t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

// answer lets one question through, once the CLI has been asked it.
func (a *heldAgent) answer() {
	a.t.Helper()
	waitFor(a.t, "the agent CLI to be asked for its login", time.Minute, func() bool {
		g, err := os.OpenFile(a.gate, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return false
		}
		defer g.Close()
		_, err = io.WriteString(g, "go\n")
		return err == nil
	})
}

// answerFromNowOn stops holding questions back.
func (a *heldAgent) answerFromNowOn() {
	a.t.Helper()
	writeFile(a.t, a.gate+".open", "")
}

const (
	claudeLoggedIn  = `echo '{"loggedIn": true}'`
	claudeLoggedOut = `echo '{"loggedIn": false}'; exit 1`
)

// holdHealth keeps the control plane from answering whether it is up until release.
func holdHealth(t *testing.T, cp *fakecontrol.Server) (release func()) {
	t.Helper()
	held := make(chan struct{})
	cp.Before(func(r *http.Request) {
		if r.URL.Path == "/healthz" {
			<-held
		}
	})
	release = sync.OnceFunc(func() { close(held) })
	t.Cleanup(release)
	return release
}

func TestTheSetupScreenOpensBeforeAnyAgentOrTheServerAnswers(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	release := holdHealth(t, cp)
	host := asAPerson(newMachine(t, cp, "host"))
	claude := host.heldAgent("claude", claudeLoggedIn)
	repo := newRepo(t, map[string]string{"index.js": "main\n"})

	c := host.terminal(repo)
	c.shows("[ share this repo ]")
	c.shows("Share this repo (" + filepath.Base(repo) + ")")
	c.shows("claude/sonnet")
	c.press(toStart, keyEnter)
	c.shows("checking your agents")
	claude.answer()
	c.shows("waiting for Clubhouse to answer")
	if n := claude.asked(); n != 1 {
		t.Errorf("claude was asked for its login %d times before the screen was complete, want once", n)
	}
	claude.answerFromNowOn()
	release()
	c.shows("sharing main · 1 file")
	out := plainText(c.output())
	for _, gone := range []string{"signed in as", "waking Clubhouse up"} {
		if strings.Contains(out, gone) {
			t.Errorf("the terminal showed %q", gone)
		}
	}
}

func TestTheSetupScreenKeepsTheAnswersUntilTheServerAndTheAgentAreReady(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host := asAPerson(newMachine(t, cp, "host"))
	claude := host.heldAgent("claude", `[ -e "$HOME/logged-in" ] && { `+claudeLoggedIn+`; exit 0; }; `+claudeLoggedOut)
	front, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := front.Addr().String()
	_ = front.Close()
	host.env = append(host.env, "CLUB_CONTROL=http://"+addr)

	c := host.terminal(t.TempDir())
	c.shows("can't reach Clubhouse right now")
	c.press(keyEnter, keyEnter, "a plnt tracker", keyWordLeft, keyLeft, keyLeft, keyLeft, "a")
	claude.answer()
	c.shows("log in: claude auth login")

	back, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = back.Close() })
	go passOn(back, strings.TrimPrefix(cp.URL, "http://"))
	c.press(toStart, keyEnter)
	c.shows("Cloud dev containers are off, so this session runs on your laptops.")
	claude.answer()
	c.shows("claude isn't logged in")
	if c.exited() {
		t.Fatal("club stopped instead of letting the person try again")
	}

	writeFile(t, filepath.Join(host.userHome(), "logged-in"), "")
	claude.answerFromNowOn()
	c.press(keyEnter)
	pin := c.pin(cp)
	if brief := sharedFile(t, cp, pin, ".club/brief.md"); !strings.Contains(brief, "a plant tracker") {
		t.Errorf("the prompt typed before the checks were done is not in the session: %q", brief)
	}
}

func passOn(l net.Listener, to string) {
	for {
		in, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer in.Close()
			out, err := net.DialTimeout("tcp", to, 10*time.Second)
			if err != nil {
				return
			}
			defer out.Close()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
			_, _ = io.Copy(in, out)
		}()
	}
}
