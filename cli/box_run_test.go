package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/boxexec"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestBoxRunExitsWithTheRemoteCodeWhileStdinStaysOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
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
		done <- Run([]string{"box", "run", "--control", cp.URL, "--pin", "box123", "--", "sh", "-c", "read line; echo got $line; exit 42"}, &out, &errOut)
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
