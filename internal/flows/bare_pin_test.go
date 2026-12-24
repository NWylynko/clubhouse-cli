package flows_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

func TestClubWithJustAPINJoinsThatSessionLikeClubJoin(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})

	pin, _ := share(t, host, repo)
	d := ana.start(ana.home, pin, "--name", "ana-bare")
	var id string
	waitFor(t, "a knock on "+pin+" under the --name given to `club "+pin+"`", time.Minute, func() bool {
		if d.exited() {
			t.Fatalf("club %s exited: %v\n%s", pin, d.err, d.output())
		}
		id = cp.PendingID(pin, "ana-bare")
		return id != ""
	})
	host.mustClub(host.home, "members", "accept", id, "--pin", pin)
	waitFor(t, "ana's work tree", time.Minute, func() bool {
		if d.exited() {
			t.Fatalf("club %s exited: %v\n%s", pin, d.err, d.output())
		}
		return strings.Contains(d.output(), "member daemon running")
	})
	if got := readFile(ana.work(pin) + "/index.js"); got != "console.log(1)\n" {
		t.Fatalf("ana's work tree has index.js = %q, want what the host shared", got)
	}
}
