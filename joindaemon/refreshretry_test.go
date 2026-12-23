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
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

type followedHub struct {
	bare     string
	host     *controlplane.Client
	member   *Joined
	failNext atomic.Bool
	failed   atomic.Int32
}

func followHub(t *testing.T, pin string) *followedHub {
	t.Helper()
	gittest.RequireBin(t)
	t.Setenv("CLUB_HOME", t.TempDir())
	ctx := context.Background()
	h := &followedHub{bare: seedCanonical(t)}
	srv := &gitserver.Server{Bare: h.bare}
	hub, err := srv.Start("main.git")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	target, err := url.Parse(hub)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: target.Scheme, Host: target.Host})
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/info/refs") && h.failNext.CompareAndSwap(true, false) {
			h.failed.Add(1)
			http.Error(w, "gone", http.StatusBadGateway)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	cp := fakecontrol.Start(t)
	host := controlplane.NewClient(cp.URL)
	h.host = host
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
	h.member = j
	if !h.reaches(h.advance(t), 3*controlplane.MemberCycle) {
		t.Fatal("setup: the daemon never followed main")
	}
	return h
}

func (h *followedHub) git(t *testing.T, args ...string) string {
	t.Helper()
	out, err := sbGit.Output(context.Background(), h.bare, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func (h *followedHub) advance(t *testing.T) string {
	t.Helper()
	sha := h.push(t)
	if err := h.host.PutConvergence(context.Background(), h.member.Session.PIN, controlplane.Convergence{MainSHA: sha}); err != nil {
		t.Fatal(err)
	}
	return sha
}

func (h *followedHub) push(t *testing.T) string {
	t.Helper()
	ctx, pin := context.Background(), h.member.Session.PIN
	c := &sbGit.Cmd{Dir: t.TempDir(), Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	for _, args := range [][]string{
		{"clone", "-q", h.bare, "."},
		{"commit", "-q", "--allow-empty", "-m", "a teammate's work"},
		{"push", "-q", "origin", "HEAD:refs/heads/main"},
	} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	return h.git(t, "rev-parse", "refs/heads/main")
}

func (h *followedHub) copied(ref string) string {
	out, _ := sbGit.Output(context.Background(), h.member.Paths.Main, "rev-parse", "-q", "--verify", ref)
	return strings.TrimSpace(out)
}

func (h *followedHub) reaches(sha string, within time.Duration) bool {
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if h.copied("refs/heads/main") == sha {
			return true
		}
	}
	return false
}

func TestAFailedRefreshIsRetriedWithoutAnotherEvent(t *testing.T) {
	h := followHub(t, "rfr215")
	h.failNext.Store(true)
	if !h.reaches(h.advance(t), 4*controlplane.MemberCycle) {
		t.Fatalf("main never reached this machine within %s of a refresh that failed %d time(s)", 4*controlplane.MemberCycle, h.failed.Load())
	}
	if n := h.failed.Load(); n != 1 {
		t.Fatalf("%d refreshes failed, want the one this test breaks", n)
	}
	if !h.member.Control.StreamLive(h.member.Session.PIN) {
		t.Fatal("the event stream was down, so the daemon would have polled every cycle anyway")
	}
}

func TestARefreshIgnoresThePortAnotherProcessLeftInTheSharedCopy(t *testing.T) {
	h := followHub(t, "rfr216")
	ctx, j := context.Background(), h.member
	h.git(t, "branch", "client/leaving", "main")
	if first := h.advance(t); !h.reaches(first, 3*controlplane.MemberCycle) || h.copied("refs/heads/client/leaving") == "" {
		t.Fatal("setup: the daemon never copied main and client/leaving")
	}

	const dead = "http://127.0.0.1:1/main.git"
	if err := sbGit.Run(ctx, j.Paths.Main, "remote", "set-url", "origin", dead); err != nil {
		t.Fatal(err)
	}
	h.git(t, "branch", "-D", "client/leaving")
	h.git(t, "branch", "client/arriving", "main")
	next := h.advance(t)
	if !h.reaches(next, 4*controlplane.MemberCycle) {
		t.Fatal("main never reached this machine while its shared copy named a port nobody listens on")
	}
	if h.copied("refs/heads/client/arriving") == "" {
		t.Fatal("a member's new branch did not arrive with main")
	}
	// This copy is what a machine serves if it takes over git.
	if h.copied("refs/heads/client/leaving") == "" {
		t.Fatal("the refresh dropped a branch the host no longer has")
	}
	if got, _ := syncengine.OriginURL(ctx, j.Paths.Main); got != dead {
		t.Fatalf("the shared copy's origin became %q, so this never tested the refresh against a dead one", got)
	}

	id := sbGit.SessionIdentity("ada", j.Session.PIN)
	base, err := syncengine.Pull(ctx, j.Paths.Work, "origin", j.Paths.Main, "", id)
	if err != nil {
		t.Fatal(err)
	}
	if base.SHA != next || base.Stale() {
		t.Fatalf("a pull in that state used main at %s (%s), want %s", base.SHA, base.Report(), next)
	}
}

func TestAMergeBringsMainEvenWhenOnlyTheMergeIsAnnounced(t *testing.T) {
	h := followHub(t, "rfr217")
	sha := h.push(t)
	// What `club conductor --once` leaves behind: it reads main for its other
	// announcement before its own copy has the merge.
	if err := h.host.PublishEvent(context.Background(), h.member.Session.PIN, controlplane.EventMergeApplied, map[string]any{
		"branch": "client/bo", "sha": sha,
	}); err != nil {
		t.Fatal(err)
	}
	if !h.reaches(sha, 3*controlplane.MemberCycle) {
		t.Fatalf("main never reached this machine within %s of the merge", 3*controlplane.MemberCycle)
	}
	if !h.member.Control.StreamLive(h.member.Session.PIN) {
		t.Fatal("the event stream was down, so the daemon would have polled every cycle anyway")
	}
}
