package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/boxexec"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func sessionWithBox(t *testing.T) (controlURL string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	t.Cleanup(sessionnet.CloseForwarders)
	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	key := sessionnet.NewKey()
	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{Relay: relay.Addr(), PIN: "box123", Key: key, WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/box123" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(controlplane.Session{
			PIN: "box123", SessionKey: key.String(), RelayAddr: relay.Addr(),
			Box: &controlplane.BoxFacts{State: controlplane.BoxReady},
		})
	}))
	t.Cleanup(cp.Close)
	return cp.URL
}

func TestBoxRunExitsWithTheRemoteCodeWhileStdinStaysOpen(t *testing.T) {
	control := sessionWithBox(t)
	stdin, typing, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() { os.Stdin = old; _ = typing.Close(); _ = stdin.Close() })

	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- Run([]string{"box", "run", "--control", control, "--pin", "box123", "--", "sh", "-c", "read line; echo got $line; exit 42"}, &out, &errOut)
	}()
	if _, err := typing.WriteString("hello\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 42 || !strings.Contains(out.String(), "got hello") {
			t.Fatalf("exit code %d, want 42\nstdout: %s\nstderr: %s", code, &out, &errOut)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("club box run is still attached after the remote command finished")
	}
}

type watchedOutput struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *watchedOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *watchedOutput) firstLine() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	line, _, ok := strings.Cut(w.buf.String(), "\n")
	if !ok {
		return ""
	}
	return line
}

func TestASignalEndsBoxRunAndStopsTheRemoteCommand(t *testing.T) {
	for _, tc := range []struct {
		sig  syscall.Signal
		code int
	}{{syscall.SIGINT, 130}, {syscall.SIGTERM, 143}} {
		t.Run(tc.sig.String(), func(t *testing.T) {
			control := sessionWithBox(t)
			null, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			old := os.Stdin
			os.Stdin = null
			t.Cleanup(func() { os.Stdin = old; _ = null.Close() })

			var out, errOut watchedOutput
			done := make(chan int, 1)
			go func() {
				done <- Run([]string{"box", "run", "--control", control, "--pin", "box123", "--", "sh", "-c", "echo $$; exec sleep 60"}, &out, &errOut)
			}()
			deadline := time.Now().Add(10 * time.Second)
			for out.firstLine() == "" {
				if time.Now().After(deadline) {
					t.Fatal("the remote command never started")
				}
				time.Sleep(20 * time.Millisecond)
			}
			pid, err := strconv.Atoi(out.firstLine())
			if err != nil {
				t.Fatal(err)
			}
			if err := syscall.Kill(os.Getpid(), tc.sig); err != nil {
				t.Fatal(err)
			}
			select {
			case code := <-done:
				if code != tc.code {
					t.Fatalf("exit code %d, want %d", code, tc.code)
				}
			case <-time.After(3 * time.Second):
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Fatal("club box run is still attached 3s after the signal")
			}
			deadline = time.Now().Add(10 * time.Second)
			for syscall.Kill(pid, 0) == nil {
				if time.Now().After(deadline) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Fatal("the remote command is still running")
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}
