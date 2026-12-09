package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/session"
)

const joinWaitChildEnv = "CLUB_JOINWAIT_CHILD_ARGS"

func TestJoinWaitDaemonChild(t *testing.T) {
	raw := os.Getenv(joinWaitChildEnv)
	if raw == "" {
		t.Skip("child half of the club join --wait tests")
	}
	var args []string
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		t.Fatal(err)
	}
	os.Exit(Run(args, os.Stdout, os.Stderr))
}

type spawned struct {
	mu   sync.Mutex
	cmds []*exec.Cmd
}

func (s *spawned) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cmds)
}

func spawnInTest(t *testing.T) *spawned {
	t.Helper()
	s := &spawned{}
	prev := spawnSelf
	spawnSelf = func(args []string) *exec.Cmd {
		b, _ := json.Marshal(args)
		c := exec.Command(os.Args[0], "-test.run=^TestJoinWaitDaemonChild$", "-test.count=1")
		c.Env = append(os.Environ(), joinWaitChildEnv+"="+string(b), "CLUB_PIN=")
		s.mu.Lock()
		s.cmds = append(s.cmds, c)
		s.mu.Unlock()
		return c
	}
	t.Cleanup(func() {
		spawnSelf = prev
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, c := range s.cmds {
			if c.Process != nil {
				_ = c.Process.Kill()
			}
		}
	})
	return s
}

func redeemServer(t *testing.T, pin string, answer func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var knocks atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/sessions/"+pin+"/redeem" {
			knocks.Add(1)
			answer(w, r)
			return
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	return srv, &knocks
}

func sse(w http.ResponseWriter, event, data string) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = w.Write([]byte("event: " + event + "\ndata: " + data + "\n\n"))
	w.(http.Flusher).Flush()
}

func run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func TestStatusSaysNotRunningWhenNothingIsJoined(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	code, out, errb := run("status", "--pin", "abc123")
	if code != 0 {
		t.Fatalf("club status exited %d: %s", code, errb)
	}
	if firstLine(out) != "not running" {
		t.Fatalf("club status first line = %q, want %q\n%s", firstLine(out), "not running", out)
	}
}

func TestJoinWaitExitsTwoWhenTheJoinIsDeclinedAndStatusSaysDeclined(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	spawnInTest(t)
	srv, _ := redeemServer(t, "dec123", func(w http.ResponseWriter, r *http.Request) {
		sse(w, "pending", `{"memberId":"m1","requestId":"r"}`)
		time.Sleep(300 * time.Millisecond)
		sse(w, "declined", `{"decision":"declined","message":"not today"}`)
	})

	code, out, errb := run("join", "dec123", "--wait", "--control", srv.URL)
	if code != exitDeclined {
		t.Fatalf("club join --wait exited %d, want %d\nstdout:\n%s\nstderr:\n%s", code, exitDeclined, out, errb)
	}
	if firstLine(out) != "declined" {
		t.Fatalf("club join --wait first line = %q, want %q\n%s", firstLine(out), "declined", out)
	}
	_, out, _ = run("status", "--pin", "dec123")
	if firstLine(out) != "declined" {
		t.Fatalf("club status after a decline: first line = %q, want %q\n%s", firstLine(out), "declined", out)
	}
}

func TestJoinWaitTimesOutStillWaitingAndDoesNotKnockTwice(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	children := spawnInTest(t)
	srv, knocks := redeemServer(t, "wai123", func(w http.ResponseWriter, r *http.Request) {
		sse(w, "pending", `{"memberId":"m1","requestId":"r"}`)
		<-r.Context().Done()
	})

	code, out, errb := run("join", "wai123", "--wait", "--timeout", "3s", "--control", srv.URL)
	if code != exitStillWaiting {
		t.Fatalf("club join --wait exited %d, want %d\nstdout:\n%s\nstderr:\n%s", code, exitStillWaiting, out, errb)
	}
	if firstLine(out) != "waiting" {
		t.Fatalf("club join --wait first line = %q, want %q\n%s", firstLine(out), "waiting", out)
	}
	_, out, _ = run("status", "--pin", "wai123")
	if firstLine(out) != "waiting" {
		t.Fatalf("club status while knocking: first line = %q, want %q\n%s", firstLine(out), "waiting", out)
	}

	code, out, _ = run("join", "wai123", "--wait", "--timeout", "1s", "--control", srv.URL)
	if code != exitStillWaiting {
		t.Fatalf("second club join --wait exited %d, want %d\n%s", code, exitStillWaiting, out)
	}
	if n := children.count(); n != 1 {
		t.Fatalf("started %d background joins, want 1 — a second --wait must wait on the running one", n)
	}
	if n := knocks.Load(); n != 1 {
		t.Fatalf("knocked %d times, want 1", n)
	}
}

func TestJoinWaitSaysWhyTheBackgroundJoinStopped(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	spawnInTest(t)
	srv, _ := redeemServer(t, "bad123", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unknown pin", http.StatusNotFound)
	})

	code, out, errb := run("join", "bad123", "--wait", "--control", srv.URL)
	if code != 1 {
		t.Fatalf("club join --wait exited %d, want 1\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	if firstLine(out) != "not running" {
		t.Fatalf("club join --wait first line = %q, want %q\n%s", firstLine(out), "not running", out)
	}
	if !strings.Contains(out+errb, "bad123") {
		t.Fatalf("club join --wait did not pass on why the join stopped:\nstdout:\n%s\nstderr:\n%s", out, errb)
	}
}

func TestJoinWaitOnAnAdmittedJoinPrintsTheWorkTreeAndExitsZero(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	children := spawnInTest(t)
	work := session.ForPin("adm123").Work
	if err := os.MkdirAll(filepath.Join(work, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := session.WriteLiveMarker("adm123", session.LiveMarker{
		PID: os.Getpid(), Role: session.RoleClient, StartedAt: now,
		State: session.StateAdmitted, WorkTree: work, ReadyAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	code, out, errb := run("join", "adm123", "--wait")
	if code != 0 {
		t.Fatalf("club join --wait exited %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	if firstLine(out) != "admitted" || !strings.Contains(out, work) {
		t.Fatalf("club join --wait = %q, want \"admitted\" and the work tree %s", out, work)
	}
	if children.count() != 0 {
		t.Fatal("started a background join for a session this machine is already in")
	}
	_, out, _ = run("status", "--pin", "adm123", "--json")
	var st session.Status
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("club status --json is not JSON: %v\n%s", err, out)
	}
	if st.State != session.StateAdmitted || st.WorkTree != work {
		t.Fatalf("club status --json = %+v, want admitted at %s", st, work)
	}
}
