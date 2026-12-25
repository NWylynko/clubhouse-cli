package flows_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

// Longer than the 10 s an ordinary request gets.
const napLength = 12 * time.Second

type nap struct {
	mu       sync.Mutex
	awakeAt  time.Time
	early    []string
	requests []string
}

// fallAsleep makes the control plane hold every request until napLength after the first one.
func fallAsleep(cp *fakecontrol.Server) *nap {
	n := &nap{}
	cp.Before(func(r *http.Request) {
		n.mu.Lock()
		if n.awakeAt.IsZero() {
			n.awakeAt = time.Now().Add(napLength)
		}
		wait := time.Until(n.awakeAt)
		line := r.Method + " " + r.URL.Path
		if wait > 0 {
			n.early = append(n.early, line)
		}
		n.requests = append(n.requests, line)
		n.mu.Unlock()
		time.Sleep(wait)
	})
	return n
}

func (n *nap) sent(line string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	count := 0
	for _, r := range n.requests {
		if r == line {
			count++
		}
	}
	return count
}

func (n *nap) onlyHealthWaited(t *testing.T) {
	t.Helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.early) == 0 {
		t.Fatal("nothing was sent while the control plane was asleep")
	}
	for _, line := range n.early {
		if line != "GET /healthz" {
			t.Fatalf("%s was sent while the control plane was asleep; all of them: %q", line, n.early)
		}
	}
}

func saysItIsWaking(t *testing.T, out string) {
	t.Helper()
	if !strings.Contains(out, "waking Clubhouse up") {
		t.Fatalf("a %s wait did not say what it was waiting for:\n%s", napLength, out)
	}
}

func hostLeft(t *testing.T, cp *fakecontrol.Server) (*machine, string) {
	t.Helper()
	host := newMachine(t, cp, "host")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})
	pin, d := share(t, host, repo)
	host.mustClub(host.home, "leave", "--pin", pin)
	waitFor(t, "the host's club to stop", time.Minute, d.exited)
	return host, pin
}

func TestSharingWhileTheControlPlaneIsAsleep(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	n := fallAsleep(cp)
	host := newMachine(t, cp, "host")
	_, d := share(t, host, newRepo(t, map[string]string{"index.js": "console.log(1)\n"}))
	saysItIsWaking(t, d.output())
	n.onlyHealthWaited(t)
}

func TestComingBackWhileTheControlPlaneIsAsleep(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host, pin := hostLeft(t, cp)
	n := fallAsleep(cp)
	d := host.start(host.home, "join", pin)
	waitFor(t, "the host to be back in the session", time.Minute, func() bool {
		if d.exited() {
			t.Fatalf("club join exited: %v\n%s", d.err, d.output())
		}
		return strings.Contains(d.output(), "member daemon running")
	})
	saysItIsWaking(t, d.output())
	n.onlyHealthWaited(t)
}

func TestEndingAndResumingWhileTheControlPlaneIsAsleep(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host, pin := hostLeft(t, cp)

	n := fallAsleep(cp)
	out := host.mustClub(host.home, "end", "--yes", "--pin", pin)
	saysItIsWaking(t, out)
	n.onlyHealthWaited(t)
	if got := n.sent("POST /v1/sessions/" + pin + "/end"); got != 1 {
		t.Fatalf("club end asked for the end %d times, want once", got)
	}

	n = fallAsleep(cp)
	d := host.start(host.home, "resume", pin)
	waitFor(t, "the session to be back", time.Minute, func() bool {
		if d.exited() {
			t.Fatalf("club resume exited: %v\n%s", d.err, d.output())
		}
		return strings.Contains(d.output(), "member daemon running")
	})
	saysItIsWaking(t, d.output())
	n.onlyHealthWaited(t)
	if got := n.sent("POST /v1/sessions"); got != 1 {
		t.Fatalf("club resume asked for the session %d times, want once", got)
	}
}
