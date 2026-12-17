package telemetry_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

type clientIngest struct {
	*httptest.Server
	mu   sync.Mutex
	rows []telemetry.Envelope
}

func startClientIngest(t *testing.T) *clientIngest {
	t.Helper()
	ing := &clientIngest{}
	ing.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var batch []telemetry.Envelope
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		ing.mu.Lock()
		ing.rows = append(ing.rows, batch...)
		ing.mu.Unlock()
		w.WriteHeader(202)
	}))
	t.Cleanup(ing.Close)
	return ing
}

func (ing *clientIngest) waitFor(t *testing.T, why string, pred func([]telemetry.Envelope) bool) []telemetry.Envelope {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		ing.mu.Lock()
		got := append([]telemetry.Envelope(nil), ing.rows...)
		ing.mu.Unlock()
		if pred(got) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: never satisfied (%d row(s))", why, len(got))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func optedIn(t *testing.T, ing *clientIngest) {
	t.Helper()
	home(t)
	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	telemetry.ForgetIngestWarnings()
	telemetry.UseMember(telemetry.MemberConfig{
		PIN: "cli001", SessionUID: "uid-cli001", MemberID: "m_laptop",
		Advertised: ing.URL, Ticket: "v1.a.b",
	})
	t.Cleanup(telemetry.StopMember)
}

func TestAnOptedInMachinesLogLinesBecomeRows(t *testing.T) {
	ing := startClientIngest(t)
	var term bytes.Buffer
	prev := logx.SetOutput(&term)
	defer logx.SetOutput(prev)
	optedIn(t, ing)

	logx.New("merger").Infof("main advanced to %s", "abc1234")
	logx.New("watcher").Warnf("dev server is unhealthy")

	rows := ing.waitFor(t, "the log rows", func(got []telemetry.Envelope) bool {
		return len(named(got, "client.log")) >= 2
	})
	byComponent := map[string]telemetry.Envelope{}
	for _, e := range named(rows, "client.log") {
		byComponent[e.Component] = e
	}
	merger, ok := byComponent["merger"]
	if !ok {
		t.Fatalf("no merger row: %+v", rows)
	}
	if merger.Level != "info" || merger.Body != "main advanced to abc1234" {
		t.Fatalf("merger row = level %q body %q", merger.Level, merger.Body)
	}
	if merger.PIN != "cli001" || merger.SessionUID != "uid-cli001" || merger.Member != "m_laptop" {
		t.Fatalf("the row does not name the session or the member: %+v", merger)
	}
	if merger.Service != "client" {
		t.Fatalf("service = %q, want client", merger.Service)
	}
	if merger.TS.IsZero() {
		t.Fatal("the row carries no timestamp")
	}
	watcher, ok := byComponent["watcher"]
	if !ok || watcher.Level != "warn" {
		t.Fatalf("watcher row = %+v", watcher)
	}

	got := term.String()
	if !strings.Contains(got, "INFO  merger main advanced to abc1234") {
		t.Fatalf("terminal output changed shape:\n%s", got)
	}
	if strings.Contains(got, "cli001") || strings.Contains(got, "telemetry") {
		t.Fatalf("telemetry leaked into the terminal:\n%s", got)
	}
}

func TestAgentActivityBecomesHarnessRows(t *testing.T) {
	ing := startClientIngest(t)
	prev := logx.SetOutput(&bytes.Buffer{})
	defer logx.SetOutput(prev)
	optedIn(t, ing)

	telemetry.EmitHarnessEvent("tool", "shell", "npm run build", "shell npm run build")
	telemetry.EmitHarnessEvent("thinking", "", strings.Repeat("z", telemetry.MaxBodyBytes*2), "")

	rows := ing.waitFor(t, "the harness rows", func(got []telemetry.Envelope) bool {
		return len(named(got, "client.harness")) >= 2
	})
	var tool, thought telemetry.Envelope
	for _, e := range named(rows, "client.harness") {
		switch e.Data["kind"] {
		case "tool":
			tool = e
		case "thinking":
			thought = e
		}
	}
	if tool.Data["tool"] != "shell" || tool.Data["activity"] != "shell npm run build" {
		t.Fatalf("tool row = %+v", tool.Data)
	}
	if tool.Body != "npm run build" {
		t.Fatalf("tool text = %q", tool.Body)
	}
	if tool.PIN != "cli001" || tool.Member != "m_laptop" {
		t.Fatalf("the harness row does not name the session: %+v", tool)
	}
	if len(thought.Body) != telemetry.MaxBodyBytes || !thought.Truncated {
		t.Fatalf("long text captured %d bytes, truncated=%v", len(thought.Body), thought.Truncated)
	}
}

func TestALogLineFromAnOptedOutMachineGoesNowhere(t *testing.T) {
	ing := startClientIngest(t)
	var term bytes.Buffer
	prev := logx.SetOutput(&term)
	defer logx.SetOutput(prev)

	home(t)
	telemetry.ForgetIngestWarnings()
	telemetry.UseMember(telemetry.MemberConfig{
		PIN: "cli002", MemberID: "m_quiet", Advertised: ing.URL, Ticket: "v1.a.b",
	})
	defer telemetry.StopMember()

	for i := 0; i < 50; i++ {
		logx.New("merger").Infof("tick %d", i)
	}
	time.Sleep(300 * time.Millisecond)
	ing.mu.Lock()
	n := len(ing.rows)
	ing.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d row(s) from a machine that never opted in", n)
	}
	if !strings.Contains(term.String(), "merger tick 49") {
		t.Fatalf("the terminal lost its lines:\n%s", term.String())
	}
}

func TestStoppingAMemberStopsTheRows(t *testing.T) {
	ing := startClientIngest(t)
	prev := logx.SetOutput(&bytes.Buffer{})
	defer logx.SetOutput(prev)
	optedIn(t, ing)

	logx.New("host").Infof("session up")
	ing.waitFor(t, "the first row", func(got []telemetry.Envelope) bool {
		return len(named(got, "client.log")) >= 1
	})
	telemetry.StopMember()

	ing.mu.Lock()
	before := len(ing.rows)
	ing.mu.Unlock()
	for i := 0; i < 50; i++ {
		logx.New("host").Infof("after close %d", i)
	}
	time.Sleep(300 * time.Millisecond)
	ing.mu.Lock()
	after := len(ing.rows)
	ing.mu.Unlock()
	if after != before {
		t.Fatalf("%d row(s) landed after the member stopped", after-before)
	}
}

func named(rows []telemetry.Envelope, name string) []telemetry.Envelope {
	var out []telemetry.Envelope
	for _, e := range rows {
		if e.Name == name {
			out = append(out, e)
		}
	}
	return out
}
