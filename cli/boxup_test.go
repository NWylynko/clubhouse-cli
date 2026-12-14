package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

type fakeBoxPlane struct {
	mu        sync.Mutex
	boxes     string
	existing  *controlplane.BoxFacts
	requested []controlplane.BoxRequest
}

func (f *fakeBoxPlane) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/healthz":
			_ = json.NewEncoder(w).Encode(controlplane.Health{OK: true, DB: "ok", Boxes: f.boxes, BoxesReason: "at capacity"})
		case r.URL.Path == "/v1/sessions/box123" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(controlplane.Session{
				PIN:       "box123",
				Endpoints: map[string]controlplane.Endpoint{controlplane.EndpointGit: {URL: "http://laptop.example/box123.git"}},
				Box:       f.existing,
			})
		case r.URL.Path == "/v1/sessions/box123/box" && r.Method == http.MethodPost:
			var req controlplane.BoxRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.requested = append(f.requested, req)
			_ = json.NewEncoder(w).Encode(controlplane.BoxFacts{State: controlplane.BoxRequested})
		case r.URL.Path == "/v1/sessions/box123/box" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(controlplane.BoxFacts{State: controlplane.BoxReady, Target: "hosted-7"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestBoxAddWithNoTargetMovesTheRunningSessionOntoAHostedBoxSeededFromItsLiveGit(t *testing.T) {
	outsideAnySession(t)
	f := &fakeBoxPlane{boxes: controlplane.BoxesAvailable}
	srv := f.serve(t)
	code, out, errb := run("box", "add", "--pin", "box123", "--control", srv.URL)
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out, errb)
	}
	if len(f.requested) != 1 || f.requested[0].SeedURL != "http://laptop.example/box123.git" {
		t.Fatalf("the box must start from the session's live git (its history), got %+v", f.requested)
	}
	for _, want := range []string{"now has a hosted box (hosted-7)", "keeps the session running when every laptop closes", "club services"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestBoxAddWithNoTargetSaysWhyWhenHostedBoxesAreUnavailable(t *testing.T) {
	outsideAnySession(t)
	f := &fakeBoxPlane{boxes: controlplane.BoxesFull}
	srv := f.serve(t)
	code, out, errb := run("box", "add", "--pin", "box123", "--control", srv.URL)
	if code == 0 || len(f.requested) != 0 || !strings.Contains(out+errb, "unavailable right now: at capacity") {
		t.Fatalf("exit %d, requests %v:\n%s%s", code, f.requested, out, errb)
	}
}

func TestBoxAddWithNoTargetRefusesASessionThatAlreadyHasABox(t *testing.T) {
	outsideAnySession(t)
	f := &fakeBoxPlane{boxes: controlplane.BoxesAvailable, existing: &controlplane.BoxFacts{State: controlplane.BoxReady}}
	srv := f.serve(t)
	code, out, errb := run("box", "add", "--pin", "box123", "--control", srv.URL)
	if code == 0 || len(f.requested) != 0 || !strings.Contains(out+errb, "already runs on a box") {
		t.Fatalf("exit %d, requests %v:\n%s%s", code, f.requested, out, errb)
	}
}

func TestBoxAddWithNoTargetOutsideASessionSaysSo(t *testing.T) {
	outsideAnySession(t)
	code, out, errb := run("box", "add")
	if code == 0 || !strings.Contains(out+errb, "not in a session") {
		t.Fatalf("exit %d:\n%s%s", code, out, errb)
	}
}
