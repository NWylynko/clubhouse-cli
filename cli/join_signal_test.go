package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

const joinChildEnv = "CLUB_JOINSIGNAL_CHILD_CONTROL"

func TestJoinSignalChild(t *testing.T) {
	control := os.Getenv(joinChildEnv)
	if control == "" {
		t.Skip("child half of TestCtrlCWhileWaitingToBeLetInWithdrawsTheKnock")
	}
	os.Exit(Run([]string{"join", "sig123", "--control", control, "--no-console"}, io.Discard, os.Stderr))
}

func TestCtrlCWhileWaitingToBeLetInWithdrawsTheKnock(t *testing.T) {
	pending := make(chan struct{})
	withdrawn := make(chan string, 1)
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions/sig123/redeem":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: pending\ndata: {\"memberId\":\"m1\",\"requestId\":\"r\",\"withdrawToken\":\"tok-sig\"}\n\n"))
			w.(http.Flusher).Flush()
			once.Do(func() { close(pending) })
			<-r.Context().Done()
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/sessions/sig123/redeem/"):
			select {
			case withdrawn <- r.Header.Get(controlplane.WithdrawTokenHeader):
			default:
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	child := exec.Command(os.Args[0], "-test.run=^TestJoinSignalChild$", "-test.count=1")
	child.Env = append(os.Environ(), joinChildEnv+"="+srv.URL, "CLUB_HOME="+t.TempDir(), "CLUB_PIN=")
	var stderr strings.Builder
	child.Stderr = &stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	reaped := make(chan struct{})
	go func() { exited <- child.Wait(); close(reaped) }()
	defer func() {
		_ = child.Process.Kill()
		<-reaped
	}()

	select {
	case <-pending:
	case err := <-exited:
		t.Fatalf("club join exited before knocking: %v\n%s", err, stderr.String())
	case <-time.After(15 * time.Second):
		t.Fatalf("club join never reached the wait\n%s", stderr.String())
	}
	time.Sleep(300 * time.Millisecond)
	if err := child.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}

	select {
	case tok := <-withdrawn:
		if tok != "tok-sig" {
			t.Fatalf("withdraw carried token %q, want the pending frame's", tok)
		}
	case err := <-exited:
		t.Fatalf("club join exited on Ctrl-C without withdrawing its knock (%v)\n%s", err, stderr.String())
	case <-time.After(5 * time.Second):
		t.Fatalf("no withdraw within 5s of Ctrl-C\n%s", stderr.String())
	}
	select {
	case err := <-exited:
		if err == nil {
			t.Fatal("club join exited 0 after Ctrl-C")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("club join still running 5s after Ctrl-C")
	}
}
