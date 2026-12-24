package flows_test

import (
	"context"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

func TestTakingOverAPythonSessionNamesPythonOnTheStartLine(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host := newMachine(t, cp, "host")
	pin, sharer := share(t, host, newRepo(t, map[string]string{
		"main.py":          "from fastapi import FastAPI\napp = FastAPI()\n",
		"requirements.txt": "fastapi\nuvicorn\n",
	}))
	if err := sharer.cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "club share to stop", time.Minute, sharer.exited)

	d := host.start(host.home, "_host", "--pin", pin, "--takeover", "--no-console")
	waitFor(t, "the takeover to go live", time.Minute, func() bool {
		if d.exited() {
			t.Fatalf("club _host --takeover exited: %v\n%s", d.err, d.output())
		}
		return strings.Contains(d.output(), "session live")
	})
	var start string
	for _, line := range strings.Split(d.output(), "\n") {
		if strings.HasSuffix(line, "starting session") {
			start = line
			break
		}
	}
	if !strings.HasPrefix(start, "project: python") {
		t.Fatalf("the takeover's start line = %q, want it to name the session's python (\"project: python … — starting session\")", start)
	}
}

func TestAMemberWhoTakesOverGitWithoutARelayCanStillSync(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	pin, sharer := share(t, host, newRepo(t, map[string]string{"index.js": "console.log(1)\n"}))
	join(t, cp, host, ana, pin)
	old := gitURL(cp, pin)
	if !strings.HasPrefix(old, "http://") {
		t.Fatalf("the session's git is at %q, want a plain address: this is about sessions without a relay", old)
	}

	if err := sharer.cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "ana to take over git", time.Minute, func() bool {
		sess, _ := cp.Session(pin)
		l := sess.Leases[controlplane.ServiceGit]
		return l.OwnerName == "ana" && l.Live(time.Now()) && gitURL(cp, pin) != old
	})

	writeFile(t, filepath.Join(ana.work(pin), "after.txt"), "after\n")
	if out, err := ana.club(ana.work(pin), "sync", "--intent", "carry on"); err != nil {
		t.Fatalf("club sync on the member that took over git: %v\n%s", err, out)
	}
	waitFor(t, "ana's work on the session's main", time.Minute, func() bool {
		return mainHas(context.Background(), gitURL(cp, pin), ana.work(pin), "after.txt", "after\n")
	})
}
