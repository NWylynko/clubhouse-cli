package conductor_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

func tickingMerger(t *testing.T, ctx context.Context, client *controlplane.Client, pin string) *conductor.Merger {
	t.Helper()
	gittest.RequireBin(t)
	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { box.Close(ctx) })
	return &conductor.Merger{
		Control: client,
		PIN:     pin,
		Host:    box,
		ID:      sbGit.SessionIdentity("conductor", pin),
	}
}

func countingControl(t *testing.T) (*controlplane.Client, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/sync"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"generation":1}`))
		default:
			w.WriteHeader(204)
		}
	}))
	t.Cleanup(srv.Close)
	return controlplane.NewClient(srv.URL), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
}

func countOf(paths []string, want string) int {
	n := 0
	for _, p := range paths {
		if p == want {
			n++
		}
	}
	return n
}

func TestConvergenceRidesTheMemberCycleRatherThanItsOwnRequest(t *testing.T) {
	ctx := context.Background()
	client, seen := countingControl(t)
	pin := "cyc001"
	out := controlplane.NewOutbox(client, pin, "m_1")
	client.RegisterOutbox(pin, out)

	m := tickingMerger(t, ctx, client, pin)
	if err := m.Tick(ctx); err != nil {
		t.Fatalf("merger tick: %v", err)
	}

	if n := countOf(seen(), "PUT /v1/sessions/"+pin+"/convergence"); n != 0 {
		t.Fatalf("merger sent %d direct convergence PUTs; it must deposit on the member cycle instead", n)
	}

	if _, err := out.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := countOf(seen(), "POST /v1/sessions/"+pin+"/members/m_1/sync"); n != 1 {
		t.Fatalf("convergence never reached the control plane via the cycle (sync calls: %d)", n)
	}
}

func TestRoleStateRidesTheMemberCycleToo(t *testing.T) {
	client, seen := countingControl(t)
	pin := "cyc002"
	out := controlplane.NewOutbox(client, pin, "m_2")
	client.RegisterOutbox(pin, out)

	board := &conductor.StateBoard{}
	board.Working("merger", "resolving a conflict")
	p := &conductor.StatePublisher{
		Control: client, PIN: pin, Board: board,
		Record: controlplane.ConductorRecord{Active: true, Elector: "nick"},
	}
	p.Publish(context.Background())

	if n := countOf(seen(), "PUT /v1/sessions/"+pin+"/conductor"); n != 0 {
		t.Fatalf("state publisher sent %d direct conductor PUTs; it must deposit on the member cycle", n)
	}
	if _, err := out.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := countOf(seen(), "POST /v1/sessions/"+pin+"/members/m_2/sync"); n != 1 {
		t.Fatalf("role state never reached the control plane via the cycle (sync calls: %d)", n)
	}
}

func TestAConductorWithNoMemberCycleStillPublishes(t *testing.T) {
	ctx := context.Background()
	client, seen := countingControl(t)
	pin := "cyc003"

	m := tickingMerger(t, ctx, client, pin)
	if err := m.Tick(ctx); err != nil {
		t.Fatalf("merger tick: %v", err)
	}

	if n := countOf(seen(), "PUT /v1/sessions/"+pin+"/convergence"); n != 1 {
		t.Fatalf("a conductor with no outbox registered must publish directly; got %d PUTs", n)
	}
}
