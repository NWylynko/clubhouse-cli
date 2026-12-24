package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/logx"
)

type fakeBoxPlane struct {
	mu        sync.Mutex
	boxes     string
	existing  *controlplane.BoxFacts
	servedAt  string
	requested []controlplane.BoxRequest
	removed   int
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
			sess := controlplane.Session{
				PIN:       "box123",
				Endpoints: map[string]controlplane.Endpoint{controlplane.EndpointGit: {URL: "http://laptop.example/box123.git"}},
				Box:       f.existing,
			}
			if f.servedAt != "" {
				sess.Endpoints[controlplane.EndpointGit] = controlplane.Endpoint{URL: f.servedAt}
				sess.Leases = map[string]controlplane.Lease{controlplane.ServiceGit: {
					Service: controlplane.ServiceGit, Owner: "m1", OwnerName: "sams-laptop", ExpiresAt: time.Now().Add(time.Minute),
				}}
			}
			_ = json.NewEncoder(w).Encode(sess)
		case r.URL.Path == "/v1/sessions/box123/box" && r.Method == http.MethodPost:
			var req controlplane.BoxRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.requested = append(f.requested, req)
			_ = json.NewEncoder(w).Encode(controlplane.BoxFacts{State: controlplane.BoxRequested})
		case r.URL.Path == "/v1/sessions/box123/box" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(controlplane.BoxFacts{State: controlplane.BoxReady, Target: "hosted-7"})
		case r.URL.Path == "/v1/sessions/box123/box" && r.Method == http.MethodDelete:
			f.removed++
			w.WriteHeader(http.StatusNoContent)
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

func TestBoxAddAsksForNoBoxWhenTheLaptopCannotHandGitOver(t *testing.T) {
	outsideAnySession(t)
	oldGit := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(oldGit.Close)
	f := &fakeBoxPlane{boxes: controlplane.BoxesAvailable, servedAt: oldGit.URL + "/main.git"}
	srv := f.serve(t)
	code, out, errb := run("box", "add", "--pin", "box123", "--control", srv.URL)
	if code == 0 || !strings.Contains(out+errb, "sams-laptop") || !strings.Contains(out+errb, "club update") {
		t.Fatalf("exit %d, want a refusal naming the laptop and what to do: %s%s", code, out, errb)
	}
	if len(f.requested) != 0 {
		t.Fatalf("a box was asked for anyway: %+v", f.requested)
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

func TestAShareStartedForABoxMovesOntoOneOnceLiveAndLogsIt(t *testing.T) {
	outsideAnySession(t)
	var mu sync.Mutex
	var lines []string
	defer logx.AddSink(func(_ time.Time, _, _, msg string) { mu.Lock(); lines = append(lines, msg); mu.Unlock() })()

	f := &fakeBoxPlane{boxes: controlplane.BoxesAvailable}
	srv := f.serve(t)
	was := controlFlag
	controlFlag = srv.URL
	t.Cleanup(func() { controlFlag = was })
	thenHostedBox(context.Background(), logx.New("start"), controlClient(nil), "box123")
	if len(f.requested) != 1 || f.requested[0].SeedURL != "http://laptop.example/box123.git" {
		t.Fatalf("the box starts from the session's live git, so it keeps the history: %+v", f.requested)
	}
	mu.Lock()
	got := strings.Join(lines, "\n")
	mu.Unlock()
	if !strings.Contains(got, "now has a hosted box (hosted-7)") {
		t.Fatalf("log:\n%s", got)
	}

	lines = nil
	off := &fakeBoxPlane{boxes: controlplane.BoxesFull}
	controlFlag = off.serve(t).URL
	thenHostedBox(context.Background(), logx.New("start"), controlClient(nil), "box123")
	mu.Lock()
	got = strings.Join(lines, "\n")
	mu.Unlock()
	if len(off.requested) != 0 || !strings.Contains(got, "keeps running on this laptop") || !strings.Contains(got, "club box add") {
		t.Fatalf("with no box free it says the session stays on the laptop:\n%s", got)
	}
}

func TestThenBoxRefusesToAlsoStartOnABox(t *testing.T) {
	outsideAnySession(t)
	code, out, errb := run("--then-box", "--box", "--control", "http://127.0.0.1:1", "--interactive=false")
	if code == 0 || !strings.Contains(out+errb, "--then-box starts on this machine") {
		t.Fatalf("exit %d: %s%s", code, out, errb)
	}
}

func TestBoxAddStartsAParkedBoxAgain(t *testing.T) {
	outsideAnySession(t)
	f := &fakeBoxPlane{boxes: controlplane.BoxesAvailable, existing: &controlplane.BoxFacts{State: controlplane.BoxParked}}
	srv := f.serve(t)
	code, out, errb := run("box", "add", "--pin", "box123", "--control", srv.URL)
	if code != 0 || len(f.requested) != 1 {
		t.Fatalf("exit %d, requests %+v:\n%s%s", code, f.requested, out, errb)
	}
}

func TestAParkedBoxCanBeRemovedAndSaysWhyItCannotRunCommands(t *testing.T) {
	outsideAnySession(t)
	f := &fakeBoxPlane{boxes: controlplane.BoxesAvailable, existing: &controlplane.BoxFacts{
		State: controlplane.BoxParked, Provider: controlplane.BoxProviderCloudflare,
	}}
	srv := f.serve(t)
	code, out, errb := run("box", "run", "--pin", "box123", "--control", srv.URL, "ls")
	if code == 0 || !strings.Contains(out+errb, "parked") || !strings.Contains(out+errb, "comes back") {
		t.Errorf("box run: exit %d, want it to say the box is parked:\n%s%s", code, out, errb)
	}
	code, out, errb = run("box", "rm", "--yes", "--pin", "box123", "--control", srv.URL)
	if code != 0 || f.removed != 1 {
		t.Fatalf("box rm: exit %d, removed %d times:\n%s%s", code, f.removed, out, errb)
	}
}
