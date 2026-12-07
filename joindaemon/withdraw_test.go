package joindaemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/session"
)

type fakeDoor struct {
	token     string
	hangOnDel bool

	mu       sync.Mutex
	pending  chan struct{}
	once     sync.Once
	deletes  []withdrawCall
	deleteCh chan struct{}
}

type withdrawCall struct {
	path, token, query string
}

func newFakeDoor(token string) *fakeDoor {
	return &fakeDoor{token: token, pending: make(chan struct{}), deleteCh: make(chan struct{}, 4)}
}

func (d *fakeDoor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/redeem"):
		w.Header().Set("Content-Type", "text/event-stream")
		frame := `{"memberId":"m1","requestId":"r"`
		if d.token != "" {
			frame += `,"withdrawToken":"` + d.token + `"`
		}
		frame += "}"
		_, _ = w.Write([]byte("event: pending\ndata: " + frame + "\n\n"))
		w.(http.Flusher).Flush()
		d.once.Do(func() { close(d.pending) })
		<-r.Context().Done()
	case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/redeem/"):
		d.mu.Lock()
		d.deletes = append(d.deletes, withdrawCall{path: r.URL.Path, token: r.Header.Get(controlplane.WithdrawTokenHeader), query: r.URL.RawQuery})
		d.mu.Unlock()
		d.deleteCh <- struct{}{}
		if d.hangOnDel {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func (d *fakeDoor) calls() []withdrawCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]withdrawCall(nil), d.deletes...)
}

func knockThenCancel(t *testing.T, door *fakeDoor) (time.Duration, error) {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	srv := httptest.NewServer(door)
	t.Cleanup(srv.Close)
	client := controlplane.NewClient(srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := resolveJoinSession(ctx, client, "wdr123", "alice", "alice-mbp", logx.New("test"))
		done <- err
	}()
	select {
	case <-door.pending:
	case <-time.After(5 * time.Second):
		t.Fatal("never reached the pending frame")
	}
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		return time.Since(start), err
	case <-time.After(10 * time.Second):
		t.Fatal("resolveJoinSession did not return after cancel")
		return 0, nil
	}
}

func TestCancellingTheWaitWithdrawsTheKnock(t *testing.T) {
	door := newFakeDoor("tok-alice")
	var reqID string
	_, err := knockThenCancel(t, door)
	if err == nil {
		t.Fatal("a cancelled wait returned no error")
	}
	calls := door.calls()
	if len(calls) != 1 {
		t.Fatalf("withdraw calls = %+v, want exactly one DELETE", calls)
	}
	c := calls[0]
	if !strings.HasPrefix(c.path, "/v1/sessions/wdr123/redeem/") {
		t.Fatalf("withdraw path = %q", c.path)
	}
	reqID = strings.TrimPrefix(c.path, "/v1/sessions/wdr123/redeem/")
	if reqID == "" {
		t.Fatal("withdraw named no request id")
	}
	if c.token != "tok-alice" {
		t.Fatalf("withdraw token header = %q, want the one from the pending frame", c.token)
	}
	if c.query != "" {
		t.Fatalf("withdraw put something in the query string: %q", c.query)
	}
	if got := session.ReadRequestID("wdr123"); got != "" {
		t.Fatalf("request id %q survived the withdrawal; the next join would resume a knock that is gone", got)
	}
}

func TestAWithdrawThatCannotLandGivesUpWithinItsTimeout(t *testing.T) {
	door := newFakeDoor("tok-bob")
	door.hangOnDel = true
	took, err := knockThenCancel(t, door)
	if err == nil {
		t.Fatal("a cancelled wait returned no error")
	}
	if len(door.calls()) != 1 {
		t.Fatalf("withdraw calls = %d, want one attempt", len(door.calls()))
	}
	if took > 3*time.Second {
		t.Fatalf("exit took %v after cancel; the withdraw must give up after ~2s", took)
	}
}

func TestAServerThatIssuedNoTokenIsNotAskedToWithdraw(t *testing.T) {
	door := newFakeDoor("")
	if _, err := knockThenCancel(t, door); err == nil {
		t.Fatal("a cancelled wait returned no error")
	}
	if calls := door.calls(); len(calls) != 0 {
		t.Fatalf("sent %d withdraw(s) without a token: %+v", len(calls), calls)
	}
}
