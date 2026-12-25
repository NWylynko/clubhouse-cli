package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/session"
)

// asleep is a control plane that answers nothing until nap after its first request.
func asleep(t *testing.T, nap time.Duration) string {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	var wakes atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wakes.CompareAndSwap(0, time.Now().Add(nap).UnixNano())
		time.Sleep(time.Until(time.Unix(0, wakes.Load())))
		if r.URL.Path == "/healthz" {
			fmt.Fprint(w, `{"ok":true}`)
			return
		}
		fmt.Fprint(w, `{"pin":"kx7m2p"}`)
	}))
	t.Cleanup(srv.Close)
	prev := controlFlag
	controlFlag = srv.URL
	t.Cleanup(func() { controlFlag = prev })
	return srv.URL
}

func TestASyncAsksASleepingControlPlaneWhetherTheDemoIsStillOn(t *testing.T) {
	syncCmd, _, err := NewRootCmd().Find([]string{"sync"})
	if err != nil {
		t.Fatal(err)
	}
	asleep(t, 4*time.Second)
	const pin = "kx7m2p"
	if err := os.MkdirAll(session.ForPin(pin).Root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := session.RecordDemo(pin, &session.Demo{By: "sam", Since: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if during, err := demoGate(syncCmd, pin, "sync"); err != nil || during {
		t.Fatalf("a demo that is over still held the sync back: during=%v err=%v", during, err)
	}
}

func TestMonitorOnceWaitsForASleepingControlPlane(t *testing.T) {
	url := asleep(t, 3*time.Second)
	cmd := NewRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"monitor", "--control", url, "--once", "--json", "--pin", "kx7m2p"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "error") || !strings.Contains(out.String(), "kx7m2p") {
		t.Fatalf("got %s, want the session", out.String())
	}
}

func TestAClubTooOldForTheControlPlaneIsToldToUpdateNotToTryAgain(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "too old", http.StatusUpgradeRequired)
	}))
	t.Cleanup(srv.Close)
	client := controlplane.NewClient(srv.URL)
	_, herr := client.Wake(context.Background())
	for name, err := range map[string]error{
		"first run":   notAnswering(client.Base, herr),
		"club box up": moveOntoHostedBox(context.Background(), &bytes.Buffer{}, client, "kx7m2p"),
	} {
		if !errors.Is(err, controlplane.ErrUpgradeRequired) || err.Error() != controlplane.ErrUpgradeRequired.Error() {
			t.Errorf("%s: said %q, want only %q", name, err, controlplane.ErrUpgradeRequired)
		}
	}
}
