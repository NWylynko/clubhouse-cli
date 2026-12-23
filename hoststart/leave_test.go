package hoststart

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/logx"
)

type leavingControl struct {
	mu       sync.Mutex
	failures int
	calls    int
	left     bool
}

func (f *leavingControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete || !strings.HasPrefix(r.URL.Path, "/v1/sessions/"+closePIN+"/members/") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.failures < 0 || f.calls <= f.failures {
		http.Error(w, "database is restarting", http.StatusInternalServerError)
		return
	}
	f.left = true
	w.WriteHeader(http.StatusNoContent)
}

func closeAndLog(t *testing.T, url string) (log string, took time.Duration) {
	t.Helper()
	r := &Running{
		PIN: closePIN, MemberID: "host", Control: controlplane.NewClient(url),
		Host: &canonical.Host{}, Dev: &devserver.Supervisor{},
		stopHB: make(chan struct{}),
	}
	var buf bytes.Buffer
	defer logx.SetOutput(logx.SetOutput(&buf))
	started := time.Now()
	if err := r.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	return buf.String(), time.Since(started)
}

func TestAHostWhoseFirstLeaveFailsIsStillOut(t *testing.T) {
	cp := &leavingControl{failures: 1}
	srv := httptest.NewServer(cp)
	t.Cleanup(srv.Close)

	log, _ := closeAndLog(t, srv.URL)
	if !cp.left {
		t.Error("one failed leave left the host in the session")
	}
	if strings.Contains(log, "you left") {
		t.Errorf("the host is out, but the log says the leave failed:\n%s", log)
	}
}

func TestALeaveThatKeepsFailingIsLoggedAndDoesNotHoldUpTheHost(t *testing.T) {
	refused := httptest.NewServer(http.NotFoundHandler())
	refused.Close()
	failing := httptest.NewServer(&leavingControl{failures: -1})
	t.Cleanup(failing.Close)

	for name, tc := range map[string]struct{ url, cause string }{
		"the control plane answers 500": {failing.URL, "database is restarting"},
		"nothing is listening":          {refused.URL, "control plane unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			log, took := closeAndLog(t, tc.url)
			if !strings.Contains(log, "you left") || !strings.Contains(log, tc.cause) {
				t.Errorf("the failed leave was not logged with its cause %q:\n%s", tc.cause, log)
			}
			if took > 3*time.Second {
				t.Errorf("leaving took %s; it retries for about a second", took)
			}
		})
	}
}
