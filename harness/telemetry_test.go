package harness_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

func TestAnAgentRunProducesHarnessRows(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	if err := os.Unsetenv(telemetry.EnvMode); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var rows []telemetry.Envelope
	ing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var batch []telemetry.Envelope
		if json.NewDecoder(r.Body).Decode(&batch) != nil {
			http.Error(w, "bad", 400)
			return
		}
		mu.Lock()
		rows = append(rows, batch...)
		mu.Unlock()
		w.WriteHeader(202)
	}))
	defer ing.Close()

	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	telemetry.ForgetIngestWarnings()
	telemetry.UseMember(telemetry.MemberConfig{
		PIN: "hrn001", SessionUID: "uid-hrn001", MemberID: "m_elector",
		Advertised: ing.URL, Ticket: "v1.a.b",
	})
	defer telemetry.StopMember()

	render(t, harness.Claude, claudeStream)

	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		got := append([]telemetry.Envelope(nil), rows...)
		mu.Unlock()
		var tools, prose int
		for _, e := range got {
			if e.Name != "client.harness" {
				continue
			}
			if e.PIN != "hrn001" || e.Member != "m_elector" || e.SessionUID != "uid-hrn001" {
				t.Fatalf("a harness row does not name the session: %+v", e)
			}
			switch e.Data["kind"] {
			case "tool":
				tools++
				if e.Data["tool"] == "" || e.Data["activity"] == "" {
					t.Fatalf("a tool row carries no tool or activity: %+v", e.Data)
				}
			case "text":
				prose++
			}
		}
		if tools >= 2 && prose >= 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the agent's steps never reached the ingest: %d tool, %d text of %d row(s)",
				tools, prose, len(got))
		}
		time.Sleep(20 * time.Millisecond)
	}
}
