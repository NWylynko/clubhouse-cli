package joindaemon

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func (f *leaseControl) seat(heights map[string]int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sess.Members = nil
	for id, h := range heights {
		f.sess.Members = append(f.sess.Members, controlplane.Member{
			ID: id, Name: id, Online: true, State: controlplane.MemberAdmitted, MainMirrorHeight: h,
		})
	}
}

func (f *leaseControl) gitStartFailures() []string {
	var out []string
	for _, s := range f.startFailures() {
		if strings.Contains(s, "serve git") {
			out = append(out, s)
		}
	}
	return out
}

func (f *leaseControl) server(members ...*Joined) string {
	for _, m := range members {
		if m.ServesGit() && f.owner(controlplane.ServiceGit) == m.MemberID {
			return m.MemberID
		}
	}
	return ""
}

func TestGitIsReTakenOnceTheOldRegistrationGoesAfterTwoMembersGotBusy(t *testing.T) {
	gittest.RequireBin(t)
	relay := handoverRelay(t)
	cp, url := newLeaseControl(t, relay.Addr(), sessionnet.NewKey())
	cp.seat(map[string]int{"a": 2, "b": 3, "c": 1})
	ctx := context.Background()

	a := handoverMember(t, url, "a")
	b := handoverMember(t, url, "b")
	c := handoverMember(t, url, "c")
	b.incumbentBound, c.incumbentBound = 200*time.Millisecond, 200*time.Millisecond

	cp.handTo(controlplane.ServiceGit, "a")
	_ = a.Placement.Tick(ctx)
	if !a.ServesGit() {
		t.Fatalf("setup: a should serve git; start failures: %v", cp.startFailures())
	}

	cp.handTo(controlplane.ServiceGit, "c")
	_ = c.Placement.Tick(ctx)
	_ = b.Placement.Tick(ctx)
	f := cp.gitStartFailures()
	if len(f) != 2 || !strings.HasPrefix(f[0], "c: ") || !strings.HasPrefix(f[1], "b: ") ||
		!strings.Contains(f[0], "busy") || !strings.Contains(f[1], "busy") {
		t.Fatalf("setup: c and then b should each have failed to start git with busy while a was still registered; start failures: %v", f)
	}
	if s := cp.server(a, b, c); s != "" || cp.owner(controlplane.ServiceGit) != "" {
		t.Fatalf("setup: git should be unplaced after both failures, but %q serves it (lease owner %q)", s, cp.owner(controlplane.ServiceGit))
	}

	a.Placement.ApplyLost(ctx, []string{controlplane.ServiceGit})
	if a.ServesGit() {
		t.Fatal("setup: a still serves git after standing down")
	}

	cycles := int(time.Duration(controlplane.DefaultLeaseTTL) * time.Second / controlplane.MemberCycle)
	for i := 0; i < cycles; i++ {
		for _, m := range []*Joined{a, b, c} {
			_ = m.Placement.Tick(ctx)
		}
		if s := cp.server(a, b, c); s != "" {
			t.Logf("%s serves git %d member cycle(s) after the old registration went", s, i+1)
			return
		}
	}
	t.Fatalf("a's registration has been gone for a whole lease TTL (%d member cycles), but nobody re-took git:\n  lease owner: %q\n  start failures: %v",
		cycles, cp.owner(controlplane.ServiceGit), cp.gitStartFailures())
}

func TestAGitStartThatCanNeverSucceedIsNotRetriedEveryCycle(t *testing.T) {
	gittest.RequireBin(t)
	relay := handoverRelay(t)
	cp, url := newLeaseControl(t, relay.Addr(), sessionnet.NewKey())
	cp.seat(map[string]int{"a": 1, "b": 3})
	ctx := context.Background()

	a := handoverMember(t, url, "a")
	b := handoverMember(t, url, "b")
	if err := sbGit.Run(ctx, b.Paths.Main, "update-ref", "-d", "refs/heads/main"); err != nil {
		t.Fatal(err)
	}

	cycles := 3 * int(time.Duration(controlplane.DefaultLeaseTTL)*time.Second/controlplane.MemberCycle)
	for i := 0; i < cycles; i++ {
		for _, m := range []*Joined{a, b} {
			_ = m.Placement.Tick(ctx)
		}
	}
	f := cp.gitStartFailures()
	if len(f) != 1 || !strings.HasPrefix(f[0], "b: ") || !strings.Contains(f[0], "no main branch") {
		t.Fatalf("b can never serve git (its copy has no main), so it should try once and then wait for something to change, not retry every cycle; %d member cycles gave start failures: %v", cycles, f)
	}
}
