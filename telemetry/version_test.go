package telemetry_test

import (
	"bytes"
	"testing"

	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

func TestEveryEnvelopeNamesTheBuildThatProducedIt(t *testing.T) {
	ig := newIngest(t, nil)
	em := telemetry.New(telemetry.Config{
		URL: ig.URL, Key: "k", Service: "control", Version: "v1.4.0-7-gdeadbee",
	})
	em.Emit("control.request.open", telemetry.Event{PIN: "ver001"})
	em.Emit("control.request.close", telemetry.Event{PIN: "ver001"})
	em.Close()

	var seen int
	for _, batch := range ig.landed() {
		for _, e := range batch {
			seen++
			if e.Version != "v1.4.0-7-gdeadbee" {
				t.Fatalf("%s arrived with version %q — the row cannot be tied to a build", e.Name, e.Version)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("%d envelope(s) landed, want 2", seen)
	}
}

func TestAnUnstampedBuildClaimsNoVersion(t *testing.T) {
	ig := newIngest(t, nil)
	em := telemetry.New(telemetry.Config{URL: ig.URL, Key: "k", Service: "relay"})
	em.Emit("relay.register", telemetry.Event{PIN: "ver002"})
	em.Close()

	var seen int
	for _, batch := range ig.landed() {
		for _, e := range batch {
			seen++
			if e.Version != "" {
				t.Fatalf("an emitter told no version stamped %q", e.Version)
			}
		}
	}
	if seen != 1 {
		t.Fatalf("%d envelope(s) landed, want 1", seen)
	}
}

func TestAnOptedInClientsRowsNameItsBuild(t *testing.T) {
	ing := startClientIngest(t)
	home(t)
	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	telemetry.ForgetIngestWarnings()
	telemetry.UseMember(telemetry.MemberConfig{
		PIN: "cli009", SessionUID: "uid-cli009", MemberID: "m_laptop",
		Advertised: ing.URL, Ticket: "v1.a.b", Version: "v2.0.1",
	})
	t.Cleanup(telemetry.StopMember)

	prev := logx.SetOutput(&bytes.Buffer{})
	defer logx.SetOutput(prev)
	logx.New("merger").Infof("landed alice's branch")

	rows := ing.waitFor(t, "a client.log row naming its build", func(got []telemetry.Envelope) bool {
		for _, e := range got {
			if e.Name == "client.log" && e.Component == "merger" {
				return true
			}
		}
		return false
	})
	for _, e := range rows {
		if e.Name != "client.log" || e.Component != "merger" {
			continue
		}
		if e.Version != "v2.0.1" {
			t.Fatalf("client.log row carries version %q, want v2.0.1", e.Version)
		}
		return
	}
}
