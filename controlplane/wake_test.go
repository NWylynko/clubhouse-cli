package controlplane

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/logx"
)

func quickWake(t *testing.T, limit, connect time.Duration) {
	t.Helper()
	l, c, s, r := wakeLimit, wakeConnect, wakeSayAfter, wakeRetry
	wakeLimit, wakeConnect, wakeSayAfter, wakeRetry = limit, connect, 50*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { wakeLimit, wakeConnect, wakeSayAfter, wakeRetry = l, c, s, r })
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func logged(t *testing.T) *lockedBuffer {
	t.Helper()
	var out lockedBuffer
	prev := logx.SetOutput(&out)
	t.Cleanup(func() { logx.SetOutput(prev) })
	return &out
}

func controlPlane(t *testing.T, health http.HandlerFunc) (*Client, func() []string) {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/healthz" {
			health(w, r)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL)
	c.WakeFirst = true
	return c, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

func healthy(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"ok":true,"db":"ok"}`) }

func TestAnAwakeControlPlaneIsAskedOnceAndNothingIsSaid(t *testing.T) {
	out := logged(t)
	c, got := controlPlane(t, healthy)
	for range 3 {
		if err := c.EndSession(context.Background(), "kx7m2p"); err != nil {
			t.Fatal(err)
		}
	}
	if s := strings.Join(got(), ", "); strings.Count(s, "GET /healthz") != 1 || !strings.HasPrefix(s, "GET /healthz") {
		t.Fatalf("sent %s, want one GET /healthz and it first", s)
	}
	if strings.Contains(out.String(), "waking") {
		t.Fatalf("an awake control plane was announced as waking:\n%s", out)
	}
}

func TestAnyAnswerThatIsNotAServerErrorCountsAsAwake(t *testing.T) {
	c, got := controlPlane(t, http.NotFound)
	if err := c.EndSession(context.Background(), "kx7m2p"); err != nil {
		t.Fatal(err)
	}
	if n := len(got()); n != 2 {
		t.Fatalf("sent %q, want one health check and the real request", got())
	}
}

func TestAWakeOutlastsTheOrdinaryRequestLimitAndServerErrors(t *testing.T) {
	quickWake(t, 10*time.Second, 5*time.Second)
	out := logged(t)
	var asked atomic.Int32
	c, got := controlPlane(t, func(w http.ResponseWriter, r *http.Request) {
		switch asked.Add(1) {
		case 1:
			time.Sleep(300 * time.Millisecond)
			http.Error(w, "still starting", http.StatusInternalServerError)
		case 2:
			http.Error(w, "still starting", http.StatusServiceUnavailable)
		default:
			healthy(w, r)
		}
	})
	c.HTTP.Timeout = 200 * time.Millisecond
	if err := c.EndSession(context.Background(), "kx7m2p"); err != nil {
		t.Fatal(err)
	}
	if want := "GET /healthz, GET /healthz, GET /healthz, POST /v1/sessions/kx7m2p/end"; strings.Join(got(), ", ") != want {
		t.Fatalf("sent %q, want %s", got(), want)
	}
	if !strings.Contains(out.String(), "waking Clubhouse up") {
		t.Fatalf("a slow wake was not announced:\n%s", out)
	}
}

func TestAControlPlaneThatNeverWakesGetsNoRealRequest(t *testing.T) {
	quickWake(t, 300*time.Millisecond, 200*time.Millisecond)
	logged(t)
	c, got := controlPlane(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no", http.StatusInternalServerError)
	})
	err := c.EndSession(context.Background(), "kx7m2p")
	if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNoConnection) {
		t.Fatalf("got %v, want unavailable but connected", err)
	}
	if !strings.Contains(err.Error(), "500") {
		t.Fatalf("%q does not say what the server answered", err)
	}
	for _, r := range got() {
		if r != "GET /healthz" {
			t.Fatalf("%s was sent to a control plane that never woke", r)
		}
	}
}

func TestNoConnectionIsToldApartFromASlowWake(t *testing.T) {
	quickWake(t, 10*time.Second, 200*time.Millisecond)
	out := logged(t)
	refused := httptest.NewServer(nil)
	refused.Close()
	unanswered := NewClient("http://control.invalid")
	unanswered.HTTP.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	for name, c := range map[string]*Client{"refused": NewClient(refused.URL), "never connects": unanswered} {
		start := time.Now()
		_, err := c.Wake(context.Background())
		if !errors.Is(err, ErrNoConnection) || !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: got %v, want no connection", name, err)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("%s: took %s to say so", name, took)
		}
	}
	if strings.Contains(out.String(), "waking") {
		t.Errorf("no connection was announced as a wake:\n%s", out)
	}
}

func TestTwoRequestsAtOnceBothWaitForOneWake(t *testing.T) {
	logged(t)
	asked, wake := make(chan struct{}, 8), make(chan struct{})
	c, got := controlPlane(t, func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-wake
		healthy(w, r)
	})
	release := sync.OnceFunc(func() { close(wake) })
	t.Cleanup(release)

	ended := make(chan error, 2)
	end := func(pin string) { ended <- c.EndSession(context.Background(), pin) }
	go end("kx7m2p")
	<-asked
	go end("kx7m2q")
	time.Sleep(300 * time.Millisecond)
	if s := strings.Join(got(), ", "); s != "GET /healthz" {
		t.Fatalf("sent %s while the control plane was asleep, want one GET /healthz", s)
	}
	release()
	for range 2 {
		if err := <-ended; err != nil {
			t.Fatal(err)
		}
	}
	if s := strings.Join(got(), ", "); strings.Count(s, "GET /healthz") != 1 || len(got()) != 3 {
		t.Fatalf("sent %s, want one GET /healthz and both real requests", s)
	}
}

func TestAWakeItsCallerGaveUpOnIsTriedAgain(t *testing.T) {
	logged(t)
	var asked atomic.Int32
	c, got := controlPlane(t, func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) == 1 {
			<-r.Context().Done()
			return
		}
		healthy(w, r)
	})
	short, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := c.EndSession(short, "kx7m2p"); err == nil {
		t.Fatal("a request whose caller gave up during the wake succeeded")
	}
	if err := c.EndSession(context.Background(), "kx7m2p"); err != nil {
		t.Fatal(err)
	}
	if want := "GET /healthz, GET /healthz, POST /v1/sessions/kx7m2p/end"; strings.Join(got(), ", ") != want {
		t.Fatalf("sent %q, want %s", got(), want)
	}
}

func TestAQuietWakeLogsNothingHoweverLongItTakes(t *testing.T) {
	quickWake(t, 10*time.Second, 5*time.Second)
	out := logged(t)
	longEnough := make(chan struct{})
	c, _ := controlPlane(t, func(w http.ResponseWriter, r *http.Request) {
		<-longEnough
		healthy(w, r)
	})
	if _, err := c.wake(context.Background(), func() { close(longEnough) }); err != nil {
		t.Fatal(err)
	}
	if out.String() != "" {
		t.Errorf("a quiet wake logged:\n%s", out)
	}
}
