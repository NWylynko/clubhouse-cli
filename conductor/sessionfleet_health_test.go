package conductor_test

import (
	"context"
	"net/http"
	"net/http/httptest"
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
	if built.DevURL != "" {
		t.Fatalf("fixture: the fleet was built after the dev endpoint was published (%q)", built.DevURL)
	}
	for _, r := range built.Fleet.Roles {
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

func (d *lateDev) publish() {
	d.t.Helper()
	if err := d.client.PutEndpoint(d.ctx, d.pin, controlplane.EndpointDev, controlplane.EndpointPut{URL: d.dev.URL}); err != nil {
		d.t.Fatal(err)
	}
}

func (d *lateDev) cycle(n int) {
	d.t.Helper()
	for i := 0; i < n; i++ {
		d.clock.add(5 * time.Second)
		if err := d.watcher.Tick(d.ctx); err != nil {
			d.t.Fatalf("tick: %v", err)
		}
	}
}

func TestAFleetBuiltBeforeTheDevEndpointExistsStillFixesADevServerAnswering503(t *testing.T) {
	d := newLateDev(t, "lat503")

	d.cycle(2)
	d.publish()
	d.cycle(1)
	d.status.Store(http.StatusServiceUnavailable)
	d.cycle(2)
	if d.calls != 0 {
		t.Fatalf("two 503s started a fix agent; the streak is three")
	}
	d.cycle(1)
	if d.calls != 1 {
		t.Fatalf("a dev server answering 503 three ticks running, published after the conductor started, started %d fix agent(s), want 1", d.calls)
	}
	if !strings.Contains(d.errLog[0], "503") {
		t.Fatalf("the fix agent was not told the dev server answered 503:\n%s", d.errLog[0])
	}
}

func TestNoDevEndpointYetDoesNotCutTheFirstStartGraceShort(t *testing.T) {
	d := newLateDev(t, "latgrc")

	d.cycle(4)
	d.status.Store(http.StatusServiceUnavailable)
	d.publish()
	d.cycle(12)
	d.status.Store(http.StatusOK)
	d.cycle(4)

	if d.calls != 0 {
		t.Fatalf("a dev server still starting a minute after its endpoint was published started %d fix agent(s); first was told:\n%s", d.calls, d.errLog[0])
	}
}
