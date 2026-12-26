package flows_test

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

func TestARefusedSessionStopsAskingAndItsGitKeepsWorking(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})
	pin, hostDaemon := share(t, host, repo)
	anaDaemon := join(t, cp, host, ana, pin)

	var mu sync.Mutex
	var asked []string
	cp.Before(func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, r.Method+" "+r.URL.Path)
	})
	askedSoFar := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
	cp.RefuseClientsAsTooOld()
	const sentence = "too old for this control plane"
	waitFor(t, "both daemons to hear that they are too old", time.Minute, func() bool {
		return strings.Contains(hostDaemon.output(), sentence) && strings.Contains(anaDaemon.output(), sentence)
	})
	time.Sleep(2 * controlplane.MemberCycle)
	heard := len(askedSoFar())
	time.Sleep(3 * controlplane.MemberCycle)
	if more := askedSoFar()[heard:]; len(more) != 0 {
		t.Errorf("two refused daemons asked %d more times in three member cycles, want none before ten minutes are over:\n%s", len(more), strings.Join(more, "\n"))
	}

	writeFile(t, filepath.Join(ana.work(pin), "late.txt"), "written after the refusal\n")
	if out := ana.mustClub(ana.work(pin), "sync", "--intent", "late work"); !strings.Contains(out, "ok sync") {
		t.Fatalf("club sync from a refused member did not report ok:\n%s", out)
	}
	waitFor(t, "ana's late work on the session's main", time.Minute, func() bool {
		return mainHas(ctx, gitURL(cp, pin), ana.work(pin), "late.txt", "written after the refusal\n")
	})
	waitFor(t, "ana's own copy of main to follow", time.Minute, func() bool {
		return mainHas(ctx, filepath.Join(ana.home, "sessions", pin, "main"), ana.work(pin), "late.txt", "written after the refusal\n")
	})
	if hostDaemon.exited() || anaDaemon.exited() {
		t.Fatal("a refused daemon stopped; its git has to keep working")
	}
}
