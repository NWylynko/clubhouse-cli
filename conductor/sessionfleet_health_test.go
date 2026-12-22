package conductor_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

type lateDev struct {
	t       *testing.T
	ctx     context.Context
	client  *controlplane.Client
	pin     string
	status  atomic.Int32
	dev     *httptest.Server
	watcher *conductor.ErrorWatcher
	fleet   *conductor.Fleet
	clock   *triggerClock
	calls   int
	errLog  []string
}

func newLateDev(t *testing.T, pin string) *lateDev {
	t.Helper()
	gittest.RequireBin(t)
	t.Setenv("CLUB_HOME", t.TempDir())
	ctx := context.Background()

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { box.Close(context.Background()) })
	logs := &devserver.LogBuffer{}
	box.Srv.LogsSince = logs.Since
	box.Srv.LogsSubscribe = logs.Subscribe
	boxURL, err := box.StartServer()
	if err != nil {
		t.Fatal(err)
	}

	cp := fakecontrol.Start(t)
	client := controlplane.NewClient(cp.URL)
	if _, err := client.Claim(ctx, controlplane.ClaimRequest{PIN: pin}); err != nil {
		t.Fatal(err)
	}
	if err := client.PutEndpoint(ctx, pin, controlplane.EndpointLogs, controlplane.EndpointPut{URL: conductor.LogsURLFromRemote(boxURL)}); err != nil {
		t.Fatal(err)
	}

	d := &lateDev{t: t, ctx: ctx, client: client, pin: pin, clock: &triggerClock{t: time.Unix(1700000000, 0)}}
	d.status.Store(http.StatusOK)
	d.dev = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(d.status.Load()))
	}))
	t.Cleanup(d.dev.Close)

	built := conductor.BuildSessionFleet(ctx, conductor.SessionFleetSpec{
		Host: box, ID: sbGit.SessionIdentity("conductor", pin), Control: client, PIN: pin,
	})
	d.fleet = built.Fleet
	if built.DevURL != "" {
		t.Fatalf("fixture: the fleet was built after the dev endpoint was published (%q)", built.DevURL)
	}
	for _, r := range append(built.Fleet.Roles, built.Fleet.Detached...) {
		if w, ok := r.(*conductor.ErrorWatcher); ok {
			d.watcher = w
		}
	}
	if d.watcher == nil {
		t.Fatalf("the fleet has no error-watcher: %s", built.Summary())
	}
	d.watcher.Now = d.clock.now
	d.watcher.Fix = func(ctx context.Context, errLog string, files map[string]string) (string, string, error) {
		d.calls++
		d.errLog = append(d.errLog, errLog)
		return "fix.txt", "patched\n", nil
	}
	return d
}

func (d *lateDev) publish(url string) {
	d.t.Helper()
	if err := d.client.PutEndpoint(d.ctx, d.pin, controlplane.EndpointDev, controlplane.EndpointPut{URL: url}); err != nil {
		d.t.Fatal(err)
	}
}

func (d *lateDev) browserURL() string {
	d.t.Helper()
	u, err := url.Parse(d.dev.URL)
	if err != nil {
		d.t.Fatal(err)
	}
	return "http://" + d.pin + ".club.localhost:" + u.Port()
}

func (d *lateDev) cycle(n int) {
	d.t.Helper()
	for i := 0; i < n; i++ {
		d.clock.add(2 * time.Second)
		if err := d.watcher.Tick(d.ctx); err != nil {
			d.t.Fatalf("tick: %v", err)
		}
	}
}

func (d *lateDev) pastFirstStart() {
	d.clock.add(3 * time.Minute)
}

func TestAFleetBuiltBeforeTheDevEndpointExistsStillFixesADevServerAnswering503(t *testing.T) {
	d := newLateDev(t, "lat503")

	d.cycle(2)
	d.publish(d.browserURL())
	d.cycle(1)
	d.pastFirstStart()
	d.cycle(1)
	d.status.Store(http.StatusServiceUnavailable)
	d.cycle(2)
	if d.calls != 0 {
		t.Fatalf("two 503s started a fix agent; the streak is three:\n%s", d.errLog[0])
	}
	d.cycle(1)
	if d.calls != 1 {
		t.Fatalf("a dev server answering 503 three ticks running, published after the conductor started, started %d fix agent(s), want 1", d.calls)
	}
	if !strings.Contains(d.errLog[0], "503") {
		t.Fatalf("the fix agent was not told the dev server answered 503:\n%s", d.errLog[0])
	}
}

func TestTheHealthProbeReachesTheDevServerOnLoopbackNotThroughDNS(t *testing.T) {
	d := newLateDev(t, "latlbk")

	d.publish(d.browserURL())
	d.cycle(1)
	d.pastFirstStart()
	d.cycle(6)
	if d.calls != 0 {
		t.Fatalf("a healthy dev server published as %s started a fix agent; it was told:\n%s", d.browserURL(), d.errLog[0])
	}
}

func TestAnUnreachableDevServerGetsNoHealthFixDuringTheFirstStart(t *testing.T) {
	for _, tc := range []struct {
		name string
		url  func(d *lateDev) string
	}{
		{"unresolvable", func(d *lateDev) string { return "http://" + d.pin + ".nosuch.invalid:1" }},
		{"refused", func(d *lateDev) string {
			d.dev.Close()
			return d.browserURL()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newLateDev(t, "latunr")
			d.cycle(2)
			d.publish(tc.url(d))
			d.cycle(85)
			if d.calls != 0 {
				t.Fatalf("an unreachable dev server started %d fix agent(s) inside the first start; first was told:\n%s", d.calls, d.errLog[0])
			}
			d.cycle(10)
			if d.calls != 1 {
				t.Fatalf("a dev server still unreachable after the first start started %d fix agent(s), want 1", d.calls)
			}
		})
	}
}

func TestOneGoodProbeDoesNotEndTheFirstStartWindow(t *testing.T) {
	d := newLateDev(t, "latflk")

	d.publish(d.browserURL())
	d.cycle(1)
	d.status.Store(http.StatusServiceUnavailable)
	d.cycle(85)
	if d.calls != 0 {
		t.Fatalf("a dev server that answered once and then 503 started %d fix agent(s) inside the first start; first was told:\n%s", d.calls, d.errLog[0])
	}
}
