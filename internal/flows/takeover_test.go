package flows_test

import (
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

func TestTakingOverAPythonSessionNamesPythonOnTheStartLine(t *testing.T) {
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
