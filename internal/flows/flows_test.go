package flows_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

func gitURL(cp *fakecontrol.Server, pin string) string {
	s, _ := cp.Session(pin)
	return s.Endpoints[controlplane.EndpointGit].URL
}

func TestAJoinedMemberGetsWhatWasSharedAndNotTheSecretsLeftOnTheHost(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host, ana := newMachineBeforeFirstRun(t, cp, "host"), newMachineBeforeFirstRun(t, cp, "ana")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n", ".gitignore": "node_modules/\n"})
	writeFile(t, filepath.Join(repo, ".env.local"), "TOKEN=hunter2\n")

	pin, _ := share(t, host, repo)
	join(t, cp, host, ana, pin)

	if got := readFile(filepath.Join(ana.work(pin), "index.js")); got != "console.log(1)\n" {
		t.Fatalf("ana's work tree has index.js = %q, want what the host committed", got)
	}
	if _, err := os.Stat(filepath.Join(ana.work(pin), ".env.local")); !os.IsNotExist(err) {
		t.Fatalf("the host's uncommitted .env.local reached ana's work tree (stat err %v)", err)
	}
}

func TestASyncedChangeLandsOnMainAndComesBackToTheSharedFolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})

	pin, _ := share(t, host, repo)
	join(t, cp, host, ana, pin)

	writeFile(t, filepath.Join(ana.work(pin), "feature.txt"), "ana's feature\n")
	if out := ana.mustClub(ana.work(pin), "sync", "--intent", "add ana's feature"); !strings.Contains(out, "ok sync") {
		t.Fatalf("club sync did not report ok:\n%s", out)
	}
	waitFor(t, "ana's feature on the session's main", time.Minute, func() bool {
		return mainHas(ctx, gitURL(cp, pin), ana.work(pin), "feature.txt", "ana's feature\n")
	})

	out := host.mustClub(repo, "sync", "--intent", "take the team's work")
	if got := readFile(filepath.Join(repo, "feature.txt")); got != "ana's feature\n" {
		t.Fatalf("club sync in the shared folder did not bring ana's merged work into it: feature.txt = %q\n%s", got, out)
	}
	if !strings.Contains(out, "brought teammates' merged work into this folder") {
		t.Fatalf("club sync brought ana's work in but did not say so:\n%s", out)
	}

	out = host.mustClub(repo, "sync", "--intent", "nothing new")
	if strings.Contains(out, "brought teammates' merged work") || !strings.Contains(out, "this folder already has everything teammates have merged") {
		t.Fatalf("a second club sync with nothing new from teammates did not say the folder is up to date:\n%s", out)
	}
}

func TestPullInTheSharedFolderBringsTeammatesMergedWorkWithoutPublishing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})

	pin, _ := share(t, host, repo)
	join(t, cp, host, ana, pin)

	writeFile(t, filepath.Join(ana.work(pin), "feature.txt"), "ana's feature\n")
	ana.mustClub(ana.work(pin), "sync", "--intent", "add ana's feature")
	waitFor(t, "ana's feature on the session's main", time.Minute, func() bool {
		return mainHas(ctx, gitURL(cp, pin), ana.work(pin), "feature.txt", "ana's feature\n")
	})

	sub := filepath.Join(repo, "src")
	writeFile(t, filepath.Join(sub, "draft.txt"), "not shared yet\n")
	out := host.mustClub(sub, "pull")
	if got := readFile(filepath.Join(repo, "feature.txt")); got != "ana's feature\n" {
		t.Fatalf("club pull in the shared folder did not bring ana's merged work into it: feature.txt = %q\n%s", got, out)
	}
	if !strings.Contains(out, "brought teammates' merged work into this folder") {
		t.Fatalf("club pull brought ana's work in but did not say so:\n%s", out)
	}
	if mainHas(ctx, gitURL(cp, pin), ana.work(pin), "src/draft.txt", "not shared yet\n") {
		t.Fatalf("club pull published the host's unsynced draft to the session's main:\n%s", out)
	}

	out = host.mustClub(repo, "pull")
	if strings.Contains(out, "brought teammates' merged work") || !strings.Contains(out, "this folder already has everything teammates have merged") {
		t.Fatalf("a second club pull with nothing new from teammates did not say the folder is up to date:\n%s", out)
	}
}

func TestLeaveStopsThisMachinesClubAndTheSessionCarriesOn(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})

	pin, _ := share(t, host, repo)
	anaDaemon := join(t, cp, host, ana, pin)

	out := ana.mustClub(ana.work(pin), "leave")
	if !strings.Contains(out, "left "+pin) {
		t.Fatalf("club leave did not say it left %s:\n%s", pin, out)
	}
	waitFor(t, "ana's club join to exit", 30*time.Second, anaDaemon.exited)
	sess, _ := cp.Session(pin)
	if sess.Status != controlplane.StatusLive {
		t.Fatalf("one member leaving ended the session: status %q", sess.Status)
	}
	for _, m := range sess.Members {
		if m.Name == "ana" && m.State != controlplane.MemberLeft {
			t.Fatalf("ana left but the control plane has her as %q", m.State)
		}
	}
	if out, err := host.club(repo, "members", "--pin", pin); err != nil {
		t.Fatalf("the host can't list members after ana left: %v\n%s", err, out)
	}
}

func TestEndStopsEveryMemberAndResumeBringsTheSessionBackFromACopy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})

	pin, hostDaemon := share(t, host, repo)
	anaDaemon := join(t, cp, host, ana, pin)
	mainBefore, err := sbGit.Output(ctx, ana.work(pin), "rev-parse", "refs/remotes/origin/main")
	if err != nil {
		t.Fatal(err)
	}

	out := host.mustClub(repo, "end", "--yes", "--pin", pin)
	if !strings.Contains(out, "ended "+pin) {
		t.Fatalf("club end did not say it ended %s:\n%s", pin, out)
	}
	waitFor(t, "every member's club to stop after the session ended", time.Minute, func() bool {
		return hostDaemon.exited() && anaDaemon.exited()
	})

	out, err = ana.club(ana.home, "join", pin, "--name", "ana")
	if err == nil || !strings.Contains(out, "club resume "+pin) {
		t.Fatalf("joining an ended session with a copy here = %v, want it to point at club resume:\n%s", err, out)
	}

	back := ana.start(ana.home, "resume", pin)
	waitFor(t, "the resumed session to serve main from ana's copy", time.Minute, func() bool {
		if back.exited() {
			t.Fatalf("club resume exited: %v\n%s", back.err, back.output())
		}
		url := gitURL(cp, pin)
		if url == "" {
			return false
		}
		got, err := sbGit.Output(ctx, ana.work(pin), "ls-remote", url, "refs/heads/main")
		return err == nil && strings.HasPrefix(got, strings.TrimSpace(mainBefore))
	})
}
