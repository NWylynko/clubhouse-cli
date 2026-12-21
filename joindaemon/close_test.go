package joindaemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

type closingControl struct {
	mu           sync.Mutex
	stop         <-chan struct{}
	unauthorized bool
	flushing     chan struct{}
	flushed      bool
	afterStop    []string
	left         chan struct{}
}

func newClosingControl(t *testing.T, unauthorized bool) (*closingControl, string) {
	cp := &closingControl{unauthorized: unauthorized, flushing: make(chan struct{}), left: make(chan struct{})}
	srv := httptest.NewServer(cp)
	t.Cleanup(srv.Close)
	return cp, srv.URL
}

func (f *closingControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	stop := f.stop
	stopped := false
	select {
	case <-stop:
		stopped = true
	default:
	}
	if stopped && r.Method == http.MethodGet {
		f.afterStop = append(f.afterStop, r.Method+" "+r.URL.Path)
	}
	f.mu.Unlock()

	path := strings.TrimPrefix(r.URL.Path, "/v1/sessions/"+handPIN)
	switch {
	case r.Method == http.MethodGet && path == "":
		_ = json.NewEncoder(w).Encode(controlplane.Session{
			PIN: handPIN, Generation: 1, Status: "live",
			Leases: map[string]controlplane.Lease{controlplane.ServiceGit: {
				Service: controlplane.ServiceGit, Owner: "elsewhere", OwnerName: "elsewhere", Generation: 1,
				ExpiresAt: time.Now().Add(time.Hour),
			}},
			Endpoints: map[string]controlplane.Endpoint{},
		})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/sync"):
		if f.unauthorized {
			http.Error(w, "not a member", http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		first := !f.flushed
		f.flushed = true
		f.mu.Unlock()
		if first {
			close(f.flushing)
			<-stop
		}
		_ = json.NewEncoder(w).Encode(controlplane.MemberSyncResult{Generation: 1})
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/members/"):
		select {
		case <-f.left:
		default:
			close(f.left)
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *closingControl) getsAfterStop() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.afterStop...)
}

func closingMember(t *testing.T, unauthorized bool) (*Joined, *closingControl) {
	t.Helper()
	gittest.RequireBin(t)
	cp, url := newClosingControl(t, unauthorized)
	j := handoverMember(t, url, "leaver")
	j.Outbox = controlplane.NewOutbox(j.Control, handPIN, j.MemberID)
	j.Placement.Outbox = j.Outbox
	cp.stop = j.stop
	return j, cp
}

func daemonLoopsAlive() []string {
	buf := make([]byte, 1<<22)
	buf = buf[:runtime.Stack(buf, true)]
	var alive []string
	for _, g := range strings.Split(string(buf), "\n\n") {
		for _, loop := range []string{"(*Joined).mirrorLoop", "(*Joined).fleetLoop", "(*Joined).publishRoleState"} {
			if strings.Contains(g, "joindaemon."+loop) {
				alive = append(alive, g)
				break
			}
		}
	}
	return alive
}

func waitForLoopsToGo(d time.Duration) []string {
	deadline := time.Now().Add(d)
	for {
		alive := daemonLoopsAlive()
		if len(alive) == 0 || time.Now().After(deadline) {
			return alive
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCloseReturnsOnlyOnceTheDaemonsLoopsHaveStopped(t *testing.T) {
	j, cp := closingMember(t, false)
	j.startLoops()

	select {
	case <-cp.flushing:
	case <-time.After(30 * time.Second):
		t.Fatal("the member cycle never reached its outbox flush")
	}
	j.Close()

	if alive := daemonLoopsAlive(); len(alive) > 0 {
		t.Errorf("Close returned while %d daemon loop goroutine(s) were still running, mid-cycle:\n\n%s",
			len(alive), strings.Join(alive, "\n\n"))
		waitForLoopsToGo(10 * time.Second)
	}
	if gets := cp.getsAfterStop(); len(gets) > 0 {
		t.Errorf("the member cycle in flight when Close was called went on to a placement tick (%v); nothing may be placed or started once the member is leaving", gets)
	}
}

func TestTheMemberCycleClosingTheDaemonItselfDoesNotDeadlock(t *testing.T) {
	j, cp := closingMember(t, true)
	j.startLoops()

	select {
	case <-cp.left:
	case <-time.After(30 * time.Second):
		t.Fatal("the control plane refused the member, but the daemon never left the session")
	}
	select {
	case <-j.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon left the session but never reported itself done")
	}
	if alive := waitForLoopsToGo(10 * time.Second); len(alive) > 0 {
		t.Fatalf("the member cycle closed the daemon itself and is stuck there:\n\n%s", strings.Join(alive, "\n\n"))
	}

	closed := make(chan struct{})
	go func() {
		j.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("a second Close after the daemon closed itself never returned")
	}
}
