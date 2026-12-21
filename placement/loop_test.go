package placement_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/placement"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

const loopPIN = "loop01"

type loopControl struct {
	t      *testing.T
	mu     sync.Mutex
	sess   controlplane.Session
	failed int
}

func newLoopControl(t *testing.T) *controlplane.Client {
	cp := &loopControl{t: t, sess: controlplane.Session{
		PIN: loopPIN, Generation: 1, Status: "live",
		Leases:    map[string]controlplane.Lease{},
		Endpoints: map[string]controlplane.Endpoint{},
		Members: []controlplane.Member{
			{ID: "m1", Name: "first", Online: true, State: controlplane.MemberAdmitted, MainMirrorHeight: 2},
			{ID: "m2", Name: "second", Online: true, State: controlplane.MemberAdmitted, MainMirrorHeight: 1},
		},
	}}
	srv := httptest.NewServer(cp)
	t.Cleanup(srv.Close)
	return controlplane.NewClient(srv.URL)
}

func (f *loopControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1/sessions/"+loopPIN)
	var req controlplane.LeaseRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	switch {
	case r.Method == http.MethodGet && path == "":
		_ = json.NewEncoder(w).Encode(f.sess)
	case r.Method == http.MethodPut && strings.HasPrefix(path, "/leases/"):
		if cur, ok := f.sess.Leases[req.Service]; ok && cur.Owner != req.MemberID && cur.Live(time.Now()) {
			http.Error(w, "held", http.StatusConflict)
			return
		}
		l := controlplane.Lease{Service: req.Service, Owner: req.MemberID, Generation: 1,
			ExpiresAt: time.Now().Add(controlplane.DefaultLeaseTTL * time.Second)}
		f.sess.Leases[req.Service] = l
		_ = json.NewEncoder(w).Encode(l)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/start-failed"):
		f.failed++
		delete(f.sess.Leases, req.Service)
		w.WriteHeader(http.StatusNoContent)
	default:
		f.t.Errorf("loopControl: unexpected %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}

func gitOnlyLoop(control *controlplane.Client, start func() error) *placement.Loop {
	return &placement.Loop{
		Control: control, PIN: loopPIN, MemberID: "m1", Name: "first",
		Serves: func(service string) bool { return service == controlplane.ServiceGit },
		Start:  func(context.Context, string) error { return start() },
	}
}

func TestATopRankedMemberWhoseGitStartWasBusyTriesAgainOnItsNextTick(t *testing.T) {
	ctx := context.Background()
	busy := true
	starts := 0
	l := gitOnlyLoop(newLoopControl(t), func() error {
		starts++
		if busy {
			return fmt.Errorf("serve git: publish git onto the session network: %w", sessionnet.ErrHolderBusy)
		}
		return nil
	})
	_ = l.Tick(ctx)
	_ = l.Tick(ctx)
	if starts != 2 || l.HoldsService(controlplane.ServiceGit) {
		t.Fatalf("while the previous holder is still registered, each tick should try git again: %d starts in 2 ticks (holds git: %v)",
			starts, l.HoldsService(controlplane.ServiceGit))
	}
	busy = false
	_ = l.Tick(ctx)
	if !l.HoldsService(controlplane.ServiceGit) {
		t.Fatalf("the previous holder let go, but the top-ranked member did not take git on its next tick (%d starts)", starts)
	}
}

func TestATopRankedMemberWhoseGitStartFailsForGoodTriesOnceUntilSomethingChanges(t *testing.T) {
	ctx := context.Background()
	starts := 0
	l := gitOnlyLoop(newLoopControl(t), func() error {
		starts++
		return errors.New("listen tcp 127.0.0.1:9418: bind: address already in use")
	})
	cycles := 3 * int(time.Duration(controlplane.DefaultLeaseTTL)*time.Second/controlplane.MemberCycle)
	for i := 0; i < cycles; i++ {
		_ = l.Tick(ctx)
	}
	if starts != 1 {
		t.Fatalf("a start that can never succeed was tried %d times in %d member cycles, want once", starts, cycles)
	}
}
