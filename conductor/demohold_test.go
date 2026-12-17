package conductor_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

func demoControl(t *testing.T, pin string, demo *atomic.Bool) (*controlplane.Client, *eventLog) {
	t.Helper()
	log := &eventLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/"+pin:
			sess := controlplane.Session{PIN: pin, Status: controlplane.StatusLive}
			if demo.Load() {
				sess.Demo = &controlplane.DemoMode{By: "nick", Since: time.Now()}
			}
			_ = json.NewEncoder(w).Encode(sess)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/events"):
			body, _ := io.ReadAll(r.Body)
			var e controlplane.EventPost
			if json.Unmarshal(body, &e) == nil {
				if e.Kind == controlplane.EventMergeRefused {
					if err := controlplane.ValidateMergeRefusedPayload(e.Payload); err != nil {
						t.Errorf("merger published an event the control plane would refuse: %v\n%s", err, body)
					}
				}
				log.mu.Lock()
				log.events = append(log.events, e)
				log.mu.Unlock()
			}
			w.WriteHeader(204)
		default:
			w.WriteHeader(204)
		}
	}))
	t.Cleanup(srv.Close)
	return controlplane.NewClient(srv.URL), log
}

func cleanBranchFixture(t *testing.T, pin string) (context.Context, *canonical.Host, *sbGit.Cmd, string) {
	t.Helper()
	gittest.RequireBin(t)
	ctx := context.Background()
	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { box.Close(ctx) })
	seed := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, seed); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	writeCommitPush(t, ctx, sc, seed, "app.txt", "base\n", "seed", "main")
	alice := filepath.Join(t.TempDir(), "alice")
	if err := sbGit.Run(ctx, "", "clone", box.Bare, alice); err != nil {
		t.Fatal(err)
	}
	ac := &sbGit.Cmd{Dir: alice, Env: sbGit.SessionIdentity("alice", pin).EnvVars()}
	if err := ac.Run(ctx, "checkout", "-B", "client/alice", "origin/main"); err != nil {
		t.Fatal(err)
	}
	writeCommitPush(t, ctx, ac, alice, "late.txt", "a late change\n", "late change", "client/alice")
	return ctx, box, ac, alice
}

func mainHas(ctx context.Context, box *canonical.Host, rel string) bool {
	_, err := sbGit.Output(ctx, box.Bare, "cat-file", "-e", "refs/heads/main:"+rel)
	return err == nil
}

func TestTheMergerHoldsAnUnacknowledgedSyncWhileDemoModeIsOn(t *testing.T) {
	var demo atomic.Bool
	demo.Store(true)
	client, events := demoControl(t, "dem001", &demo)
	ctx, box, _, _ := cleanBranchFixture(t, "dem001")

	merger := &conductor.Merger{Host: box, ID: sbGit.SessionIdentity("conductor", "dem001"), Control: client, PIN: "dem001"}
	for i := 0; i < 3; i++ {
		if err := merger.Tick(ctx); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}
	if mainHas(ctx, box, "late.txt") {
		t.Fatal("the merger merged a sync that did not acknowledge demo mode onto main mid-demo")
	}
	held := events.of(controlplane.EventMergeRefused)
	if len(held) != 1 || held[0].Payload["reason"] != string(controlplane.RefusedDemoMode) {
		t.Fatalf("want exactly one demo-mode refusal for the held branch, got %+v", held)
	}

	demo.Store(false)
	if err := merger.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if !mainHas(ctx, box, "late.txt") {
		t.Fatal("the held branch did not merge once demo mode was off")
	}
}

func TestTheMergerMergesASyncThatAcknowledgedDemoMode(t *testing.T) {
	var demo atomic.Bool
	demo.Store(true)
	client, events := demoControl(t, "dem002", &demo)
	ctx, box, ac, _ := cleanBranchFixture(t, "dem002")
	if err := ac.Run(ctx, "push", "origin", "+HEAD:"+controlplane.DemoAckRefPrefix+"client/alice"); err != nil {
		t.Fatal(err)
	}

	merger := &conductor.Merger{Host: box, ID: sbGit.SessionIdentity("conductor", "dem002"), Control: client, PIN: "dem002"}
	if err := merger.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if !mainHas(ctx, box, "late.txt") {
		t.Fatal("a sync that acknowledged demo mode was not merged")
	}
	if held := events.of(controlplane.EventMergeRefused); len(held) != 0 {
		t.Fatalf("an acknowledged sync was reported as held: %+v", held)
	}
}
