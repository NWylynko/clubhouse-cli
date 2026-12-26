package controlplane_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

type versionGate struct {
	mu     sync.Mutex
	tooOld bool
	asked  int
	events int
}

func (g *versionGate) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked++
	res := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: r}
	switch {
	case g.tooOld:
		res.StatusCode = http.StatusUpgradeRequired
		res.Body = io.NopCloser(strings.NewReader("club is too old for this control plane"))
	case strings.HasSuffix(r.URL.Path, "/events"):
		g.events++
		body, server := io.Pipe()
		context.AfterFunc(r.Context(), func() { _ = server.CloseWithError(r.Context().Err()) })
		res.Body = body
	default:
		res.Body = io.NopCloser(strings.NewReader("{}"))
	}
	return res, nil
}

func (g *versionGate) set(tooOld bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tooOld, g.asked, g.events = tooOld, 0, 0
}

func (g *versionGate) counts() (asked, events int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.asked, g.events
}

func TestAClientRefusedAsTooOldAsksAgainOnlyEveryTenMinutes(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	telemetry.StopMember()
	synctest.Test(t, func(t *testing.T) {
		defer telemetry.StopMember()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		gate := &versionGate{}
		c := controlplane.NewClient("http://control.invalid")
		c.HTTP = &http.Client{Transport: gate}
		c.RememberMembership("oldpin", "m-old", "secret-old")

		// What the daemons do every member cycle.
		cycle := func() (syncErr, leaseErr error) {
			time.Sleep(controlplane.MemberCycle)
			_, syncErr = c.MemberSync(ctx, "oldpin", "m-old", controlplane.MemberSync{})
			_, leaseErr = c.ClaimLease(ctx, "oldpin", controlplane.LeaseRequest{Service: controlplane.ServiceGit, MemberID: "m-old"})
			return syncErr, leaseErr
		}
		cyclesPer := func(d time.Duration) int { return int(d / controlplane.MemberCycle) }

		for range cyclesPer(time.Minute) {
			if syncErr, leaseErr := cycle(); syncErr != nil || leaseErr != nil {
				t.Fatalf("a client nobody refuses: sync %v, lease %v", syncErr, leaseErr)
			}
		}
		if asked, _ := gate.counts(); asked != 2*cyclesPer(time.Minute) {
			t.Fatalf("a client nobody refuses asked %d times in a minute, want every one of its %d", asked, 2*cyclesPer(time.Minute))
		}

		gate.set(true)
		c.Watch(ctx, "oldpin")
		for range cyclesPer(time.Hour) {
			syncErr, leaseErr := cycle()
			for _, err := range []error{syncErr, leaseErr} {
				if !errors.Is(err, controlplane.ErrUpgradeRequired) || err.Error() != controlplane.ErrUpgradeRequired.Error() {
					t.Fatalf("a refused client got %v, want only %q", err, controlplane.ErrUpgradeRequired)
				}
			}
		}
		if asked, _ := gate.counts(); asked < 6 || asked > 3*7 {
			t.Fatalf("a refused client asked %d times in an hour, want about one round every ten minutes", asked)
		}

		gate.set(false)
		for range cyclesPer(10*time.Minute + 30*time.Second) {
			_, _ = cycle()
		}
		if syncErr, leaseErr := cycle(); syncErr != nil || leaseErr != nil {
			t.Fatalf("accepted again for ten minutes, but: sync %v, lease %v", syncErr, leaseErr)
		}
		if _, events := gate.counts(); events != 1 {
			t.Fatalf("accepted again, the session stream was opened %d times, want once", events)
		}
		cancel()
		synctest.Wait()
	})
}
