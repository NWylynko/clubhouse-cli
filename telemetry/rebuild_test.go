package telemetry_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

func TestRebuildingAMemberWhileTheIngestIsRefusingDoesNotWedgeTheProcess(t *testing.T) {
	prev := logx.SetOutput(&bytes.Buffer{})
	defer logx.SetOutput(prev)

	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case arrived <- struct{}{}:
		default:
		}
		<-release
		http.Error(w, "no", 500)
	}))
	defer srv.Close()

	home(t)
	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	telemetry.ForgetIngestWarnings()
	base := telemetry.MemberConfig{
		PIN: "cli003", SessionUID: "uid-cli003", MemberID: "m_laptop",
		Advertised: srv.URL, Ticket: "v1.ticket.one",
	}
	telemetry.UseMember(base)
	defer telemetry.StopMember()

	logx.New("host").Infof("session up")
	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the emitter never posted a batch")
	}

	renewed := base
	renewed.Ticket = "v1.ticket.two"
	done := make(chan struct{})
	go func() {
		defer close(done)
		telemetry.UseMember(renewed)
	}()

	close(release)

	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("UseMember never returned — the member lock is held across the emitter's shutdown")
	}

	line := make(chan struct{})
	go func() {
		logx.New("host").Infof("still here")
		close(line)
	}()
	select {
	case <-line:
	case <-time.After(10 * time.Second):
		t.Fatal("a log line blocked behind the member lock")
	}
}

func TestRebuildingAMemberWithNoAdvertisedIngestDoesNotDeadlockOnItsOwnWarning(t *testing.T) {
	prev := logx.SetOutput(&bytes.Buffer{})
	defer logx.SetOutput(prev)

	home(t)
	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	telemetry.ForgetIngestWarnings()
	defer telemetry.StopMember()

	done := make(chan struct{})
	go func() {
		defer close(done)
		telemetry.UseMember(telemetry.MemberConfig{
			PIN: "cli004", SessionUID: "uid-cli004", MemberID: "m_laptop",
			Advertised: "http://127.0.0.1:1/v1/telemetry", Ticket: "v1.a.b",
		})
		telemetry.UseMember(telemetry.MemberConfig{
			PIN: "cli004", SessionUID: "uid-cli004", MemberID: "m_laptop",
			Advertised: "", Ticket: "v1.a.b",
		})
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("UseMember never returned — it warned while holding the member lock the sink needs")
	}
}
