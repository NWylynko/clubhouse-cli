package hoststart

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
)

const closePIN = "close1"

type heartbeatControl struct {
	mu       sync.Mutex
	stop     <-chan struct{}
	flushing chan struct{}
	flushed  bool
	order    []string
}

func (f *heartbeatControl) note(what string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.order = append(f.order, what)
}

func (f *heartbeatControl) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.order...)
}

func (f *heartbeatControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/sessions/"+closePIN)
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/sync"):
		f.mu.Lock()
		first := !f.flushed
		f.flushed = true
		f.mu.Unlock()
		if first {
			close(f.flushing)
			<-f.stop
			time.Sleep(300 * time.Millisecond)
		}
		f.note("heartbeat answered")
		_ = json.NewEncoder(w).Encode(controlplane.MemberSyncResult{Generation: 1})
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/members/"):
		f.note("member left")
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func heartbeatAlive() []string {
	buf := make([]byte, 1<<22)
	buf = buf[:runtime.Stack(buf, true)]
	var alive []string
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "hoststart.(*Running).heartbeat") {
			alive = append(alive, g)
		}
	}
	return alive
}

func TestRunningCloseReturnsOnlyOnceTheHeartbeatHasStopped(t *testing.T) {
	stopHB := make(chan struct{})
	cp := &heartbeatControl{stop: stopHB, flushing: make(chan struct{})}
	srv := httptest.NewServer(cp)
	t.Cleanup(srv.Close)

	client := controlplane.NewClient(srv.URL)
	r := &Running{
		PIN: closePIN, MemberID: "host", Control: client,
		Host: &canonical.Host{}, Dev: &devserver.Supervisor{},
		Outbox: controlplane.NewOutbox(client, closePIN, "host"),
		stopHB: stopHB, demoted: make(chan struct{}),
	}
	r.startHeartbeat(context.Background(), &devserver.LogBuffer{})

	select {
	case <-cp.flushing:
	case <-time.After(30 * time.Second):
		t.Fatal("the heartbeat never reached its member cycle")
	}
	if err := r.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}

	if alive := heartbeatAlive(); len(alive) > 0 {
		t.Errorf("Close returned while the heartbeat was still mid-cycle:\n\n%s", strings.Join(alive, "\n\n"))
		deadline := time.Now().Add(10 * time.Second)
		for len(heartbeatAlive()) > 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if got := cp.events(); len(got) != 2 || got[0] != "heartbeat answered" || got[1] != "member left" {
		t.Errorf("the host's last heartbeat must finish before it leaves the session; the control plane saw %v", got)
	}
}
