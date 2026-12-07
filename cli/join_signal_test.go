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
		t.Skip("child half of the Ctrl-C join tests")
	}
	os.Exit(Run([]string{"join", "sig123", "--control", control, "--no-console"}, io.Discard, os.Stderr))
}

type ctrlCResult struct {
	withdrawals []string
	exitErr     error
	exitAfter   time.Duration
	stderr      string
}

func ctrlCWhileWaiting(t *testing.T, pendingFrame string, deleteStatus int) ctrlCResult {
	t.Helper()
	pending := make(chan struct{})
	var once sync.Once
	var mu sync.Mutex
	var withdrawals []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions/sig123/redeem":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: pending\ndata: " + pendingFrame + "\n\n"))
			w.(http.Flusher).Flush()
			once.Do(func() { close(pending) })
			<-r.Context().Done()
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/sessions/sig123/redeem/"):
			mu.Lock()
			withdrawals = append(withdrawals, r.Header.Get(controlplane.WithdrawTokenHeader))
			mu.Unlock()
			if deleteStatus == http.StatusUnauthorized {
				http.Error(w, "this club is too old for this control plane — upgrade", deleteStatus)
				return
			}
			w.WriteHeader(deleteStatus)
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
	signalled := time.Now()
	var res ctrlCResult
	select {
	case res.exitErr = <-exited:
		res.exitAfter = time.Since(signalled)
	case <-time.After(10 * time.Second):
		t.Fatalf("club join still running 10s after Ctrl-C\n%s", stderr.String())
	}
	mu.Lock()
	res.withdrawals = append([]string(nil), withdrawals...)
	mu.Unlock()
	res.stderr = stderr.String()
	return res
}

func afterTheKnock(stderr string) []string {
	var out []string
	seen := false
	for _, line := range strings.Split(strings.TrimSpace(stderr), "\n") {
		if strings.Contains(line, "waiting to be let into") && !seen {
			seen = true
			continue
		}
		if seen && strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

func TestCtrlCWhileWaitingToBeLetInWithdrawsTheKnock(t *testing.T) {
	res := ctrlCWhileWaiting(t, `{"memberId":"m1","requestId":"r","withdrawToken":"tok-sig"}`, http.StatusNoContent)
	if len(res.withdrawals) != 1 || res.withdrawals[0] != "tok-sig" {
		t.Fatalf("withdrawals = %q, want one carrying the pending frame's token\n%s", res.withdrawals, res.stderr)
	}
	if res.exitErr == nil {
		t.Fatal("club join exited 0 after Ctrl-C")
	}
}

func TestCtrlCAgainstAControlPlaneWithoutWithdrawExitsQuietlyAndPromptly(t *testing.T) {
	res := ctrlCWhileWaiting(t, `{"memberId":"m1","requestId":"r"}`, http.StatusUnauthorized)
	if len(res.withdrawals) != 0 {
		t.Fatalf("asked a control plane that issued no token to withdraw: %q", res.withdrawals)
	}
	if res.exitErr == nil {
		t.Fatal("club join exited 0 after Ctrl-C")
	}
	if ee, ok := res.exitErr.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
		t.Fatalf("exit = %v, want a plain exit status 1, not death by signal", res.exitErr)
	}
	if res.exitAfter > 2*time.Second {
		t.Fatalf("took %v to exit after Ctrl-C", res.exitAfter)
	}
	lines := afterTheKnock(res.stderr)
	if len(lines) != 1 {
		t.Fatalf("Ctrl-C printed %d lines after the wait, want exactly one:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	for _, bad := range []string{"WARN", "ERROR", "context canceled", "could not withdraw", "too old"} {
		if strings.Contains(lines[0], bad) {
			t.Fatalf("Ctrl-C line %q contains %q", lines[0], bad)
		}
	}
	if !strings.Contains(lines[0], "stopped waiting to be let into sig123") {
		t.Fatalf("Ctrl-C line = %q, want it to say the wait was stopped", lines[0])
	}
}
