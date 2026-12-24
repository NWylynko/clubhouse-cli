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
	reads     []int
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
			if len(f.reads) > 0 {
				status := f.reads[0]
				if len(f.reads) > 1 {
					f.reads = f.reads[1:]
				}
				if status != http.StatusOK {
					http.Error(w, "not found", status)
					return
				}
				_ = json.NewEncoder(w).Encode(controlplane.BoxFacts{State: controlplane.BoxProvisioning})
				return
			}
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

func TestBoxAddStopsWaitingWhenItsBoxIsRemoved(t *testing.T) {
	outsideAnySession(t)
	f := &fakeBoxPlane{boxes: controlplane.BoxesAvailable, reads: []int{200, 404}}
	srv := f.serve(t)
	type result struct {
		code int
		text string
	}
	done := make(chan result, 1)
	go func() {
		code, out, errb := run("box", "add", "--pin", "box123", "--control", srv.URL)
		done <- result{code, out + errb}
	}()
	select {
	case r := <-done:
		if r.code == 0 || !strings.Contains(r.text, "was removed") {
			t.Fatalf("exit %d, want a failure that says the box was removed:\n%s", r.code, r.text)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting for a box that is gone")
	}
}

func TestWaitForBoxOutlastsFailedReads(t *testing.T) {
	f := &fakeBoxPlane{reads: []int{200, 404, 503, 404, 503, 503, 200}}
	srv := f.serve(t)
	client := &controlplane.Client{Base: srv.URL}
	_, err := client.WaitForBox(context.Background(), "box123", 7*time.Second)
	if err == nil || !strings.Contains(err.Error(), "was still \"provisioning\"") {
		t.Fatalf("err %v, want it to wait until its time limit", err)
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
