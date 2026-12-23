package joindaemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/session"
)

func TestAFailedRefreshIsRetriedWithoutAnotherEvent(t *testing.T) {
	gittest.RequireBin(t)
	t.Setenv("CLUB_HOME", t.TempDir())
	ctx := context.Background()
	const pin = "rfr215"

	bare := seedCanonical(t)
	srv := &gitserver.Server{Bare: bare}
	hub, err := srv.Start("main.git")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	target, err := url.Parse(hub)
	if err != nil {
		t.Fatal(err)
	}
	var failNext atomic.Bool
	var failed atomic.Int32
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: target.Scheme, Host: target.Host})
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/info/refs") && failNext.CompareAndSwap(true, false) {
			failed.Add(1)
			http.Error(w, "gone", http.StatusBadGateway)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	cp := fakecontrol.Start(t)
	host := controlplane.NewClient(cp.URL)
	claim, err := host.Claim(ctx, controlplane.ClaimRequest{PIN: pin, HostMachine: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	host.RememberMembership(pin, claim.MemberID, claim.Secret)
	// Every service, so the member only follows: an agent logged in on this
	// machine would otherwise make it take the conductor.
	for _, svc := range controlplane.Services {
		if _, err := host.ClaimLease(ctx, pin, controlplane.LeaseRequest{
			Service: svc, MemberID: claim.MemberID, TTLSeconds: 600,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := host.PutEndpoint(ctx, pin, controlplane.EndpointGit, controlplane.EndpointPut{
		URL: front.URL + target.Path, Generation: claim.Session.Generation,
	}); err != nil {
		t.Fatal(err)
	}

	inv, err := host.Invite(ctx, pin, controlplane.MemberJoinRequest{Name: "ada", Role: controlplane.RoleClient})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLUB_HOME", t.TempDir())
	if err := session.WriteMembership(pin, inv.MemberID, inv.Secret); err != nil {
		t.Fatal(err)
	}
	j, err := Join(ctx, Options{PIN: pin, Name: "ada", Control: controlplane.NewClient(cp.URL)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(j.Close)

	advance := func() string {
		t.Helper()
		work := t.TempDir()
		c := &sbGit.Cmd{Dir: work, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
		for _, args := range [][]string{
			{"clone", "-q", bare, "."},
			{"commit", "-q", "--allow-empty", "-m", "a teammate's work"},
			{"push", "-q", "origin", "HEAD:refs/heads/main"},
		} {
			if err := c.Run(ctx, args...); err != nil {
				t.Fatal(err)
			}
		}
		sha, err := sbGit.Output(ctx, bare, "rev-parse", "refs/heads/main")
		if err != nil {
			t.Fatal(err)
		}
		sha = strings.TrimSpace(sha)
		if err := host.PutConvergence(ctx, pin, controlplane.Convergence{MainSHA: sha}); err != nil {
			t.Fatal(err)
		}
		return sha
	}
	reaches := func(sha string, within time.Duration) bool {
		for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if got, _ := sbGit.Output(ctx, j.Paths.Main, "rev-parse", "refs/heads/main"); strings.TrimSpace(got) == sha {
				return true
			}
		}
		return false
	}

	if !reaches(advance(), 3*controlplane.MemberCycle) {
		t.Fatal("setup: the daemon never followed main")
	}
	failNext.Store(true)
	next := advance()
	if !reaches(next, 4*controlplane.MemberCycle) {
		t.Fatalf("main never reached this machine within %s of a refresh that failed %d time(s)", 4*controlplane.MemberCycle, failed.Load())
	}
	if failed.Load() != 1 {
		t.Fatalf("%d refreshes failed, want the one this test breaks", failed.Load())
	}
	if !j.Control.StreamLive(pin) {
		t.Fatal("the event stream was down, so the daemon would have polled every cycle anyway")
	}
}
