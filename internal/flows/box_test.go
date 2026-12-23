package flows_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"github.com/nwylynko/clubhouse-cli/session"
)

type boxMove struct {
	t         *testing.T
	cp        *fakecontrol.Server
	pin       string
	host, ana *machine
	box       *machine
	boxID     string
}

func laptopSession(t *testing.T) *boxMove {
	t.Helper()
	cp := fakecontrol.Start(t)
	cp.UseRelay()
	b := &boxMove{t: t, cp: cp, host: newMachine(t, cp, "host"), ana: newMachine(t, cp, "ana"), box: newMachine(t, cp, "box")}
	b.pin, _ = share(t, b.host, newRepo(t, map[string]string{"notes.txt": "hello\n"}))
	join(t, cp, b.host, b.ana, b.pin)
	b.sync("before.txt")
	b.waitForMain(b.host, "before.txt")
	if got := gitURL(cp, b.pin); !strings.HasPrefix(got, "club://") {
		t.Fatalf("the laptop serves git at %q, want the session's club:// address", got)
	}
	var secret string
	b.boxID, secret = cp.InviteBox(b.pin)
	b.box.env = append(b.box.env, "CLUB_MEMBER_ID="+b.boxID, "CLUB_MEMBER_SECRET="+secret)
	return b
}

func (b *boxMove) startBox() *daemon {
	return b.box.start(b.box.home, "_host", "--pin", b.pin, "--seed-url", gitURL(b.cp, b.pin), "--serve-only", "--takeover")
}

func (b *boxMove) sync(file string) {
	b.t.Helper()
	writeFile(b.t, filepath.Join(b.ana.work(b.pin), file), file+"\n")
	b.ana.mustClub(b.ana.work(b.pin), "sync", "--intent", "add "+file)
}

func (b *boxMove) main(m *machine) string { return filepath.Join(m.home, "sessions", b.pin, "main") }

func (b *boxMove) has(m *machine, ref, file string) bool {
	return sbGit.Run(context.Background(), b.main(m), "cat-file", "-e", ref+":"+file) == nil
}

func (b *boxMove) waitForMain(m *machine, file string) {
	b.t.Helper()
	waitFor(b.t, file+" on "+m.name+"'s main", time.Minute, func() bool { return b.has(m, "main", file) })
}

func (b *boxMove) holder() string {
	s, _ := b.cp.Session(b.pin)
	return s.Leases[controlplane.ServiceGit].Owner
}

func (b *boxMove) generation() int {
	s, _ := b.cp.Session(b.pin)
	return s.Generation
}

func (b *boxMove) waitForBoxToServe(d *daemon) {
	b.t.Helper()
	waitFor(b.t, "the box to serve git", time.Minute, func() bool {
		if d.exited() {
			b.t.Fatalf("the box exited: %v", d.err)
		}
		return strings.Contains(d.output(), "serving session git at") && b.holder() == b.boxID
	})
}

// onceCopied runs fn while the box waits, after it has copied main and before
// it asks the laptop to pause.
func (b *boxMove) onceCopied(fn func()) {
	var once sync.Once
	b.cp.Before(func(r *http.Request) {
		if r.Header.Get(controlplane.MemberHeader) == b.boxID && session.IsBareRepo(b.main(b.box)) {
			once.Do(fn)
		}
	})
}

func (b *boxMove) onClaim(fn func()) {
	var once sync.Once
	b.cp.Before(func(r *http.Request) {
		if r.Header.Get(controlplane.MemberHeader) == b.boxID && r.Method == http.MethodPost && r.URL.Path == "/v1/sessions" {
			once.Do(fn)
		}
	})
}

func (b *boxMove) breakBoxesCopy() {
	if err := os.WriteFile(filepath.Join(b.main(b.box), "config"), []byte("[broken\n"), 0o644); err != nil {
		b.t.Error(err)
	}
}

func TestWorkSyncedWhileABoxCopiesTheProjectIsOnTheBoxWhenItServes(t *testing.T) {
	t.Parallel()
	b := laptopSession(t)
	landed := false
	b.onceCopied(func() {
		if b.has(b.box, "main", "between.txt") {
			t.Error("the box already has the sync that was meant to land after its copy")
		}
		writeFile(t, filepath.Join(b.ana.work(b.pin), "between.txt"), "between.txt\n")
		if out, err := b.ana.club(b.ana.work(b.pin), "sync", "--intent", "between"); err != nil {
			t.Errorf("sync while the box copies: %v\n%s", err, out)
			return
		}
		for deadline := time.Now().Add(30 * time.Second); !b.has(b.host, "main", "between.txt"); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Error("the laptop never merged the sync")
				return
			}
		}
		landed = true
	})
	b.waitForBoxToServe(b.startBox())
	if !landed {
		t.Fatal("no sync landed between the copy and the claim, so this proves nothing")
	}
	for _, ref := range []string{"main", "client/ana"} {
		if !b.has(b.box, ref, "between.txt") {
			t.Errorf("the box serves %s without the work synced while it was copying", ref)
		}
	}

	b.sync("after.txt")
	b.ana.mustClub(b.ana.work(b.pin), "conductor", "--once", "--pin", b.pin)
	b.waitForMain(b.box, "after.txt")
	for _, m := range []*machine{b.host, b.ana} {
		var out string
		waitFor(t, m.name+"'s club pull to bring what was merged on the box", 30*time.Second, func() bool {
			out, _ = m.club(m.work(b.pin), "pull")
			return readFile(filepath.Join(m.work(b.pin), "after.txt")) != ""
		})
		if !strings.Contains(out, "ok pull") {
			t.Errorf("%s: club pull said:\n%s", m.name, out)
		}
	}
}

func TestEverySyncSucceedsWhileABoxTakesOver(t *testing.T) {
	t.Parallel()
	b := laptopSession(t)
	d := b.startBox()
	var files []string
	var slowest time.Duration
	for i, after := 0, 0; after < 3; i++ {
		if strings.Contains(d.output(), "serving session git at") {
			after++
		}
		if d.exited() || i > 200 {
			t.Fatalf("the box never served (exited %v)", d.exited())
		}
		file := "during-" + strconv.Itoa(i) + ".txt"
		began := time.Now()
		b.sync(file)
		slowest = max(slowest, time.Since(began))
		files = append(files, file)
	}
	t.Logf("%d syncs, slowest %s", len(files), slowest.Round(time.Millisecond))
	for _, f := range files {
		if !b.has(b.box, "client/ana", f) {
			t.Errorf("%s was synced without an error and is not on the box", f)
		}
	}
}

func TestABoxThatDiesDuringThePauseLeavesTheLaptopServing(t *testing.T) {
	t.Parallel()
	b := laptopSession(t)
	was, gen := b.holder(), b.generation()
	claiming, dead := make(chan struct{}), make(chan struct{})
	b.onClaim(func() { close(claiming); <-dead })
	d := b.startBox()
	select {
	case <-claiming:
	case <-time.After(time.Minute):
		t.Fatal("the box never tried to claim")
	}
	b.cp.Before(func(r *http.Request) {
		if r.Header.Get(controlplane.MemberHeader) == b.boxID {
			<-r.Context().Done()
		}
	})
	if err := d.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the box to die", 10*time.Second, d.exited)

	b.sync("after-the-box-died.txt")
	b.waitForMain(b.host, "after-the-box-died.txt")
	if b.holder() != was || b.generation() != gen {
		t.Fatalf("git moved from %s (generation %d) to %s (%d)", was, gen, b.holder(), b.generation())
	}
	close(dead)
}

func TestABoxThatCannotCatchUpNeverTakesGit(t *testing.T) {
	t.Parallel()
	b := laptopSession(t)
	was, gen := b.holder(), b.generation()
	b.onceCopied(b.breakBoxesCopy)
	d := b.startBox()
	waitFor(t, "the box to give up", time.Minute, d.exited)
	if d.err == nil || !strings.Contains(b.cp.BoxBootFailure(b.pin), "catch up with") {
		t.Fatalf("the box exited with %v and told the control plane %q", d.err, b.cp.BoxBootFailure(b.pin))
	}
	if b.holder() != was || b.generation() != gen {
		t.Fatal("the box took git without a complete copy")
	}
	began := time.Now()
	b.sync("after-the-box-gave-up.txt")
	if took := time.Since(began); took > 15*time.Second {
		t.Errorf("the next sync took %s: the box left the laptop paused", took)
	}
	b.waitForMain(b.host, "after-the-box-gave-up.txt")
}

func TestABoxThatFailsAfterItsClaimGivesGitBack(t *testing.T) {
	t.Parallel()
	b := laptopSession(t)
	was, gen := b.holder(), b.generation()
	b.onClaim(b.breakBoxesCopy)
	d := b.startBox()
	waitFor(t, "the box to give up", time.Minute, d.exited)
	if d.err == nil || b.generation() == gen {
		t.Fatalf("the box was meant to claim and then fail: exit %v, generation %d → %d", d.err, gen, b.generation())
	}
	waitFor(t, "the laptop to hold git again", 30*time.Second, func() bool { return b.holder() == was })
	b.sync("after-the-box-failed.txt")
	b.waitForMain(b.host, "after-the-box-failed.txt")
}

func TestABoxRefusesToTakeGitFromAHostThatCannotPause(t *testing.T) {
	t.Parallel()
	b := laptopSession(t)
	host := newMachine(t, b.cp, "oldhost")
	id, secret := b.cp.InviteBox(b.pin)
	host.env = append(host.env, "CLUB_MEMBER_ID="+id, "CLUB_MEMBER_SECRET="+secret)
	// A `_host` that also conducts offers no pause, as a club from before it.
	old := host.start(host.home, "_host", "--pin", b.pin, "--takeover", "--no-console")
	waitFor(t, "the host without a pause to serve", time.Minute, func() bool {
		return strings.Contains(old.output(), "session live") && b.holder() == id
	})
	gen := b.generation()
	d := b.startBox()
	waitFor(t, "the box to refuse", time.Minute, d.exited)
	if d.err == nil || !strings.Contains(b.cp.BoxBootFailure(b.pin), "club update") {
		t.Fatalf("the box exited with %v and told the control plane %q", d.err, b.cp.BoxBootFailure(b.pin))
	}
	if b.holder() != id || b.generation() != gen {
		t.Fatal("the box took git from a host that could not pause")
	}
}
