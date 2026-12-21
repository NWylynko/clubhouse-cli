package sessionmodel_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

type hmMember struct {
	name, branch, work, mirror string
	id                         sbGit.Identity
}

func hmSetup(t *testing.T) (context.Context, string, *canonical.Host, *hmMember, *hmMember) {
	t.Helper()
	gittest.RequireBin(t)
	ctx := context.Background()
	dir := t.TempDir()
	host, err := canonical.Create(ctx, filepath.Join(dir, "host"), pin)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string) *hmMember {
		mb := &hmMember{name: name, branch: "client/" + name, id: sbGit.SessionIdentity(name, pin),
			work: filepath.Join(dir, name, "work"), mirror: filepath.Join(dir, name, "main")}
		if err := syncengine.CloneClient(ctx, host.Bare, mb.work, mb.branch, mb.id); err != nil {
			t.Fatal(err)
		}
		if err := sbGit.Run(ctx, "", "clone", "--bare", host.Bare, mb.mirror); err != nil {
			t.Fatal(err)
		}
		return mb
	}
	return ctx, dir, host, mk("m0"), mk("m1")
}

func hmEditSync(t *testing.T, ctx context.Context, mb *hmMember, line string) {
	t.Helper()
	path := filepath.Join(mb.work, "app.txt")
	body, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(body, line+"\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := syncengine.Sync(ctx, mb.work, mb.branch, "origin", mb.mirror, "hm sync", mb.id); err != nil {
		t.Fatalf("%s sync: %v", mb.name, err)
	}
}

func hmServe(t *testing.T, ctx context.Context, dir string, x *hmMember) *canonical.Host {
	t.Helper()
	_ = sbGit.Run(ctx, x.work, "push", "--quiet", x.mirror, "HEAD:refs/heads/"+x.branch)
	next, err := canonical.OpenAt(x.mirror, filepath.Join(dir, "merge-"+x.name), pin)
	if err != nil {
		t.Fatal(err)
	}
	if err := next.EnsureWork(ctx); err != nil {
		t.Fatal(err)
	}
	return next
}

func hmDrain(t *testing.T, ctx context.Context, host *canonical.Host) string {
	t.Helper()
	m := &conductor.Merger{Host: host, ID: sbGit.SessionIdentity("conductor", pin), Harness: "model", Resolve: unionResolver}
	for range 4 {
		if err := m.Tick(ctx); err != nil {
			t.Fatalf("merger tick: %v", err)
		}
	}
	body, _ := sbGit.Output(ctx, host.Bare, "show", "main:app.txt")
	return body
}

func TestHostMoveCarriesAnotherMembersSyncedBranch(t *testing.T) {
	ctx, dir, old, m0, m1 := hmSetup(t)
	hmEditSync(t, ctx, m0, "m0-synced")

	if err := syncengine.CatchUp(ctx, old.Bare, m1.mirror); err != nil {
		t.Fatal(err)
	}
	next := hmServe(t, ctx, dir, m1)
	for _, mb := range []*hmMember{m0, m1} {
		mirror := mb.mirror
		if mb == m1 {
			mirror = ""
		}
		if err := syncengine.Repoint(ctx, mb.work, mirror, m1.mirror, mb.id); err != nil {
			t.Fatal(err)
		}
	}

	if main := hmDrain(t, ctx, next); !strings.Contains(main, "m0-synced") {
		t.Fatalf("m0 synced before the git host moved, but the new host's main lacks it:\n%s", main)
	}
}

func TestVanishedHostMemberOffersItsSyncedBranchAfterRepoint(t *testing.T) {
	ctx, dir, old, m0, m1 := hmSetup(t)
	hmEditSync(t, ctx, m0, "m0-synced")
	if err := os.RemoveAll(filepath.Dir(old.Bare)); err != nil {
		t.Fatal(err)
	}

	next := hmServe(t, ctx, dir, m1)
	if err := syncengine.Repoint(ctx, m0.work, m0.mirror, m1.mirror, m0.id); err != nil {
		t.Fatal(err)
	}
	pushed, err := syncengine.OfferBranch(ctx, m0.work, m0.branch)
	if err != nil || !pushed {
		t.Fatalf("offer m0's branch: pushed=%v err=%v", pushed, err)
	}
	if again, err := syncengine.OfferBranch(ctx, m0.work, m0.branch); err != nil || !again {
		t.Fatalf("offering again before the merge is harmless and still pushes: pushed=%v err=%v", again, err)
	}

	if main := hmDrain(t, ctx, next); !strings.Contains(main, "m0-synced") {
		t.Fatalf("m0 re-offered its branch to the new host, but main lacks it:\n%s", main)
	}
	if pushed, err := syncengine.OfferBranch(ctx, m0.work, m0.branch); err != nil || pushed {
		t.Fatalf("m0's branch is on main, so nothing should be offered: pushed=%v err=%v", pushed, err)
	}
}

func TestVanishedHostCarriesTheBranchOfAMemberWhoLeft(t *testing.T) {
	ctx, dir, old, m0, m1 := hmSetup(t)
	hmEditSync(t, ctx, m0, "m0-synced")
	if err := syncengine.RefreshMirror(ctx, m1.mirror); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(m0.work)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(old.Bare)); err != nil {
		t.Fatal(err)
	}

	next := hmServe(t, ctx, dir, m1)
	if main := hmDrain(t, ctx, next); !strings.Contains(main, "m0-synced") {
		t.Fatalf("m0 synced and left, then the host vanished; m1's copy should have carried m0's branch:\n%s", main)
	}
}

func TestRejoinAfterHostMoveChecksOutTheBranchAsItWas(t *testing.T) {
	ctx, dir, old, m0, m1 := hmSetup(t)
	hmEditSync(t, ctx, m0, "m0-first")
	hmDrain(t, ctx, old)
	hmEditSync(t, ctx, m0, "m0-second")
	hmDrain(t, ctx, old)

	if err := syncengine.CatchUp(ctx, old.Bare, m1.mirror); err != nil {
		t.Fatal(err)
	}
	hmServe(t, ctx, dir, m1)

	fresh := filepath.Join(dir, "m0-again", "work")
	if err := syncengine.CloneClient(ctx, m1.mirror, fresh, m0.branch, m0.id); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(fresh, "app.txt"))
	if !strings.Contains(string(body), "m0-second") {
		t.Fatalf("m0 rejoined after the host moved and got a stale tree:\n%s", body)
	}
}

func TestOfferBranchSendsOnlyWhatWasSynced(t *testing.T) {
	ctx, dir, old, m0, m1 := hmSetup(t)
	hmEditSync(t, ctx, m0, "m0-synced")
	path := filepath.Join(m0.work, "app.txt")
	body, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(body, "m0-local-only\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &sbGit.Cmd{Dir: m0.work, Env: m0.id.EnvVars()}
	if err := c.Run(ctx, "commit", "-qam", "local work before pull"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(old.Bare)); err != nil {
		t.Fatal(err)
	}

	next := hmServe(t, ctx, dir, m1)
	if err := syncengine.Repoint(ctx, m0.work, m0.mirror, m1.mirror, m0.id); err != nil {
		t.Fatal(err)
	}
	if _, err := syncengine.OfferBranch(ctx, m0.work, m0.branch); err != nil {
		t.Fatal(err)
	}
	main := hmDrain(t, ctx, next)
	if !strings.Contains(main, "m0-synced") || strings.Contains(main, "m0-local-only") {
		t.Fatalf("main should carry m0's synced work and not its unsynced commit:\n%s", main)
	}
}
