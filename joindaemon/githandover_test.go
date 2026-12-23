package joindaemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

const handPIN = "hand01"

type leaseControl struct {
	t       *testing.T
	mu      sync.Mutex
	sess    controlplane.Session
	failed  []string
	cutover []string
}

func newLeaseControl(t *testing.T, relay string, key sessionnet.Key) (*leaseControl, string) {
	cp := &leaseControl{t: t, sess: controlplane.Session{
		PIN: handPIN, Generation: 1, Status: "live",
		RelayAddr: relay, SessionKey: key.String(),
		Leases:    map[string]controlplane.Lease{},
		Endpoints: map[string]controlplane.Endpoint{},
	}}
	srv := httptest.NewServer(cp)
	t.Cleanup(srv.Close)
	return cp, srv.URL
}

func (f *leaseControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	base := "/v1/sessions/" + handPIN
	path := strings.TrimPrefix(r.URL.Path, base)
	switch {
	case r.Method == http.MethodGet && path == "":
		_ = json.NewEncoder(w).Encode(f.view())
	case r.Method == http.MethodPut && strings.HasPrefix(path, "/leases/"):
		var req controlplane.LeaseRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		cur, held := f.sess.Leases[req.Service]
		if held && cur.Owner != req.MemberID && cur.Live(time.Now()) {
			http.Error(w, "held by "+cur.Owner, http.StatusConflict)
			return
		}
		l := controlplane.Lease{Service: req.Service, Owner: req.MemberID, OwnerName: req.Name,
			Generation: f.sess.Generation, ExpiresAt: time.Now().Add(controlplane.DefaultLeaseTTL * time.Second)}
		f.sess.Leases[req.Service] = l
		_ = json.NewEncoder(w).Encode(l)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/start-failed"):
		var req controlplane.LeaseRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.failed = append(f.failed, req.MemberID+": "+req.StartFailReason)
		delete(f.sess.Leases, req.Service)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && path == "/cutover":
		var req controlplane.CutoverRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.sess.Generation++
		f.sess.Endpoints[controlplane.EndpointGit] = controlplane.Endpoint{URL: req.NewGitURL, Source: "cutover"}
		f.cutover = append(f.cutover, req.NewGitURL)
		_ = json.NewEncoder(w).Encode(f.view())
	case r.Method == http.MethodPut && strings.HasPrefix(path, "/endpoints/"):
		_ = json.NewEncoder(w).Encode(f.view())
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/members/") && strings.HasSuffix(path, "/sync"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/members/"), "/sync")
		var req controlplane.MemberSync
		_ = json.NewDecoder(r.Body).Decode(&req)
		res := controlplane.MemberSyncResult{Generation: f.sess.Generation}
		for _, svc := range req.Hold {
			if l, ok := f.sess.Leases[svc]; !ok || l.Owner != id || !l.Live(time.Now()) {
				res.Lost = append(res.Lost, svc)
			}
		}
		_ = json.NewEncoder(w).Encode(res)
	case r.Method == http.MethodPut && path == "/convergence":
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && path == "/events":
		w.WriteHeader(http.StatusNoContent)
	default:
		f.t.Errorf("leaseControl: unexpected %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}

func (f *leaseControl) view() controlplane.Session {
	out := f.sess
	out.Leases = map[string]controlplane.Lease{}
	for k, v := range f.sess.Leases {
		if v.Live(time.Now()) {
			out.Leases[k] = v
		}
	}
	return out
}

func (f *leaseControl) handTo(service, owner string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sess.Leases[service] = controlplane.Lease{Service: service, Owner: owner, OwnerName: owner,
		Generation: f.sess.Generation, ExpiresAt: time.Now().Add(controlplane.DefaultLeaseTTL * time.Second)}
}

func (f *leaseControl) owner(service string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.view().Leases[service].Owner
}

func (f *leaseControl) startFailures() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.failed...)
}

func handoverRelay(t *testing.T) *sessionnet.Relay {
	t.Helper()
	r := sessionnet.NewRelay()
	r.AllowUnauthenticated = true
	if err := r.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start relay: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func handoverMember(t *testing.T, controlURL, id string) *Joined {
	t.Helper()
	root := filepath.Join(t.TempDir(), id)
	paths := session.Paths{
		Root: root, Main: filepath.Join(root, "main"), Work: filepath.Join(root, "work"),
		Cursors: filepath.Join(root, "cursors.json"), Checkout: filepath.Join(root, ".scratch", "main"),
	}
	seed := t.TempDir()
	gc := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity(id, handPIN).EnvVars()}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "seed"}} {
		if err := gc.Run(context.Background(), args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := sbGit.Run(context.Background(), "", "clone", "-q", "--bare", seed, paths.Main); err != nil {
		t.Fatal(err)
	}
	j := &Joined{
		Session: session.Session{PIN: handPIN, Branch: "client/" + id},
		Paths:   paths, MemberID: id, Name: id,
		Control: controlplane.NewClient(controlURL),
		stop:    make(chan struct{}), log: logx.New("join-" + id),
	}
	j.Placement = j.newPlacementLoop()
	t.Cleanup(func() { _ = j.stopService(context.Background(), controlplane.ServiceGit) })
	return j
}

func TestHandingGitToAnotherMemberSticksWhileTheOldHolderStandsDown(t *testing.T) {
	gittest.RequireBin(t)
	relay := handoverRelay(t)
	cp, url := newLeaseControl(t, relay.Addr(), sessionnet.NewKey())
	ctx := context.Background()

	a := handoverMember(t, url, "a")
	c := handoverMember(t, url, "c")
	cp.handTo(controlplane.ServiceGit, "a")
	if err := a.Placement.Tick(ctx); err != nil {
		t.Fatalf("a taking git: %v", err)
	}
	if !a.ServesGit() || cp.owner(controlplane.ServiceGit) != "a" {
		t.Fatalf("setup: a should serve git (owner %q, failures %v)", cp.owner(controlplane.ServiceGit), cp.startFailures())
	}

	cp.handTo(controlplane.ServiceGit, "c")
	stoodDown := make(chan struct{})
	go func() {
		defer close(stoodDown)
		time.Sleep(time.Second)
		a.Placement.ApplyLost(ctx, []string{controlplane.ServiceGit})
	}()

	err := c.Placement.Tick(ctx)
	<-stoodDown
	if f := cp.startFailures(); err != nil || len(f) > 0 || !c.ServesGit() {
		t.Fatalf("git was handed to c, and a stood down a second later, but c handed the lease back instead of serving it:\n  tick error: %v\n  start failures: %v\n  c serves git: %v",
			err, f, c.ServesGit())
	}
	if o := cp.owner(controlplane.ServiceGit); o != "c" {
		t.Fatalf("after the hand-off the git lease is held by %q, want c", o)
	}
	if a.ServesGit() {
		t.Fatal("a still serves git after standing down")
	}
}

func TestAHolderThatNeverStandsDownStillGetsTheLeaseHandedBackAfterTheBound(t *testing.T) {
	gittest.RequireBin(t)
	relay := handoverRelay(t)
	key := sessionnet.NewKey()
	cp, url := newLeaseControl(t, relay.Addr(), key)
	ctx := context.Background()

	stuck, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{Relay: relay.Addr(), PIN: handPIN, Service: "git", Key: key})
	if err != nil {
		t.Fatalf("the stuck holder registering: %v", err)
	}
	defer stuck.Close()

	c := handoverMember(t, url, "c")
	c.incumbentBound = time.Second
	cp.handTo(controlplane.ServiceGit, "c")

	began := time.Now()
	err = c.Placement.Tick(ctx)
	took := time.Since(began)
	if err == nil || c.ServesGit() {
		t.Fatalf("the previous holder never stood down, yet c's tick returned %v and c serves git = %v", err, c.ServesGit())
	}
	if took < time.Second || took > 5*time.Second {
		t.Fatalf("c gave up after %s, want just after its 1s bound", took)
	}
	f := cp.startFailures()
	if len(f) != 1 || !strings.Contains(f[0], "did not stand down within 1s") || !strings.Contains(f[0], "busy") {
		t.Fatalf("c should hand the lease back once, naming the holder that would not stand down; start failures: %v", f)
	}
	if o := cp.owner(controlplane.ServiceGit); o != "" {
		t.Fatalf("after giving up, the git lease is still held by %q, want it handed back", o)
	}
}

func TestTheOldGitHolderStandsDownAsSoonAsItHearsOfTheHandOff(t *testing.T) {
	gittest.RequireBin(t)
	relay := handoverRelay(t)
	key := sessionnet.NewKey()
	cp, url := newLeaseControl(t, relay.Addr(), key)
	ctx := context.Background()

	a := handoverMember(t, url, "a")
	a.Outbox = controlplane.NewOutbox(a.Control, handPIN, "a")
	a.Placement.Outbox = a.Outbox
	cp.handTo(controlplane.ServiceGit, "a")
	if err := a.Placement.Tick(ctx); err != nil || !a.ServesGit() {
		t.Fatalf("setup: a taking git: %v (serves %v)", err, a.ServesGit())
	}

	cp.handTo(controlplane.ServiceGit, "c")
	a.standDownIfMoved(controlplane.Event{Kind: "lease.handover", Payload: map[string]any{
		"service": controlplane.ServiceGit, "to": "c", "memberId": "c",
	}})
	if a.ServesGit() {
		t.Fatal("a heard git was handed to c but still serves it")
	}
	next, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{Relay: relay.Addr(), PIN: handPIN, Service: "git", Key: key})
	if err != nil {
		t.Fatalf("a stood down, but the relay still refuses the next git holder: %v", err)
	}
	_ = next.Close()
}

func TestTheWaitEndsInTimeToHandTheLeaseBackWithinTheTicksDeadline(t *testing.T) {
	gittest.RequireBin(t)
	relay := handoverRelay(t)
	key := sessionnet.NewKey()
	cp, url := newLeaseControl(t, relay.Addr(), key)

	stuck, err := sessionnet.Serve(context.Background(), sessionnet.HolderConfig{Relay: relay.Addr(), PIN: handPIN, Service: "git", Key: key})
	if err != nil {
		t.Fatalf("the stuck holder registering: %v", err)
	}
	defer stuck.Close()

	c := handoverMember(t, url, "c")
	cp.handTo(controlplane.ServiceGit, "c")
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	err = c.Placement.Tick(ctx)
	if err == nil || c.ServesGit() {
		t.Fatalf("the previous holder never stood down, yet c's tick returned %v and c serves git = %v", err, c.ServesGit())
	}
	if ctx.Err() != nil {
		t.Fatalf("c waited out its whole tick (%v), leaving no time to hand the lease back", ctx.Err())
	}
	if f := cp.startFailures(); len(f) != 1 || !strings.Contains(f[0], "did not stand down") {
		t.Fatalf("c should have handed the lease back before its tick's deadline; start failures: %v", f)
	}
}
