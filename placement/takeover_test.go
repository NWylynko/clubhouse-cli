package placement_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/placement"
)

type fakePlane struct {
	mu   sync.Mutex
	sess controlplane.Session
}

func newFakePlane(t *testing.T, pin string, members ...controlplane.Member) (*fakePlane, *controlplane.Client) {
	t.Helper()
	p := &fakePlane{sess: controlplane.Session{
		PIN: pin, Generation: 2, Status: "live",
		Endpoints: map[string]controlplane.Endpoint{},
		Leases:    map[string]controlplane.Lease{},
		Members:   members,
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/"+pin:
			_ = json.NewEncoder(w).Encode(p.sess)
		case (r.Method == http.MethodPut || r.Method == http.MethodPost) && strings.HasPrefix(r.URL.Path, "/v1/sessions/"+pin+"/leases/"):
			r.URL.Path = strings.TrimSuffix(r.URL.Path, "/renew")
			var req controlplane.LeaseRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if cur, ok := p.sess.Leases[req.Service]; ok && cur.Live(time.Now()) && cur.Owner != req.MemberID {
				http.Error(w, "held", http.StatusConflict)
				return
			}
			l := controlplane.Lease{Service: req.Service, Owner: req.MemberID, OwnerName: req.Name,
				Generation: p.sess.Generation, ExpiresAt: time.Now().Add(time.Duration(req.TTLSeconds) * time.Second)}
			p.sess.Leases[req.Service] = l
			_ = json.NewEncoder(w).Encode(l)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return p, controlplane.NewClient(srv.URL)
}

func (p *fakePlane) takeOver() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sess.Generation++
	p.sess.Leases = map[string]controlplane.Lease{}
}

func (p *fakePlane) hold(service, owner string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sess.Leases[service] = controlplane.Lease{Service: service, Owner: owner, OwnerName: owner,
		Generation: p.sess.Generation, ExpiresAt: time.Now().Add(time.Minute)}
}

func (p *fakePlane) join(m controlplane.Member) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sess.Members = append(p.sess.Members, m)
}

func survivor(t *testing.T) (*fakePlane, *placement.Loop, *[]string) {
	t.Helper()
	ada := controlplane.Member{ID: "m_ada", Name: "ada", Role: controlplane.RoleClient, Online: true, Harness: "claude"}
	p, c := newFakePlane(t, "tkovr1", ada)
	var started []string
	loop := &placement.Loop{
		Control: c, PIN: "tkovr1", MemberID: ada.ID, Name: "ada", Machine: "laptop", TTLSeconds: 30,
		Start: func(_ context.Context, svc string) error { started = append(started, svc); return nil },
		Stop:  func(context.Context, string) error { return nil },
	}
	return p, loop, &started
}

func TestASurvivorLeavesTheWipedLeasesToTheHostThatJustTookOver(t *testing.T) {
	ctx := context.Background()
	p, ada, started := survivor(t)
	if err := ada.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if !ada.HoldsService(controlplane.ServiceGit) {
		t.Fatalf("fixture: ada does not hold git (started %v)", *started)
	}

	p.takeOver()
	ada.ApplyLost(ctx, controlplane.Services)
	*started = nil

	if err := ada.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*started) != 0 {
		t.Fatalf("ada re-claimed %v the moment a takeover wiped the leases — the host that took over has not claimed yet, and her claim moves the session's generation under its announce", *started)
	}

	p.hold(controlplane.ServiceGit, "m_box")
	if err := ada.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if ada.HoldsService(controlplane.ServiceGit) {
		t.Fatal("ada took git from the live owner")
	}
}

func TestASurvivorClaimsAgainOnceTheSessionMovesOnWithoutTheNewHost(t *testing.T) {
	ctx := context.Background()
	p, ada, started := survivor(t)
	if err := ada.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	p.takeOver()
	ada.ApplyLost(ctx, controlplane.Services)
	*started = nil
	if err := ada.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*started) != 0 {
		t.Fatalf("fixture: ada claimed straight away: %v", *started)
	}

	p.join(controlplane.Member{ID: "m_bo", Name: "bo", Role: controlplane.RoleClient, Online: true})
	if err := ada.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if !ada.HoldsService(controlplane.ServiceGit) {
		t.Fatal("the session moved on and nobody claimed git, but ada still waits for the host that took over")
	}
}

func TestALeaseLostToALiveOwnerIsNotWaitedOn(t *testing.T) {
	ctx := context.Background()
	p, ada, _ := survivor(t)
	if err := ada.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	p.hold(controlplane.ServiceGit, "m_bo")
	ada.ApplyLost(ctx, []string{controlplane.ServiceGit})

	p.mu.Lock()
	l := p.sess.Leases[controlplane.ServiceGit]
	l.ExpiresAt = time.Now().Add(-time.Second)
	p.sess.Leases[controlplane.ServiceGit] = l
	p.mu.Unlock()

	if err := ada.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if !ada.HoldsService(controlplane.ServiceGit) {
		t.Fatal("bo's lease expired and ada, the best-ranked member, did not claim it")
	}
}

func TestAMemberThatNeverHeldTheLeaseAlsoLeavesWipedLeasesToTheNewHost(t *testing.T) {
	ctx := context.Background()
	ada := controlplane.Member{ID: "m_zz", Name: "ada", Role: controlplane.RoleClient, Online: true, Harness: "claude"}
	bo := controlplane.Member{ID: "m_aa", Name: "bo", Role: controlplane.RoleClient, Online: true, Harness: "claude"}
	p, c := newFakePlane(t, "tkovr2", ada, bo)
	p.hold(controlplane.ServiceGit, ada.ID)
	p.hold(controlplane.ServiceDev, ada.ID)
	p.hold(controlplane.ServiceConductor, ada.ID)
	var started []string
	boLoop := &placement.Loop{
		Control: c, PIN: "tkovr2", MemberID: bo.ID, Name: "bo", Machine: "laptop-b", TTLSeconds: 30,
		Start: func(_ context.Context, svc string) error { started = append(started, svc); return nil },
		Stop:  func(context.Context, string) error { return nil },
	}
	if err := boLoop.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(started) != 0 {
		t.Fatalf("fixture: bo claimed while ada holds everything: %v", started)
	}

	p.takeOver()
	if err := boLoop.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(started) != 0 {
		t.Fatalf("bo claimed %v straight after a takeover wiped the leases", started)
	}
}
