package monitor_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/monitor"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func fakeControlPlane(t *testing.T, sess controlplane.Session) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/"+sess.PIN {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(sess)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func TestMonitorShowsTheDevURLClubSiteShowsWhileAClubIsLiveHere(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLUB_HOME", home)
	t.Cleanup(sessionnet.CloseForwarders)
	const pin = "mnsite"

	if err := (session.Session{PIN: pin, Role: session.RoleClient, Branch: "client/bo"}).Save(); err != nil {
		t.Fatal(err)
	}
	const siteURL = "http://" + pin + ".club.localhost:27905"
	if err := session.WriteLiveMarker(pin, session.LiveMarker{
		PID: os.Getpid(), Role: session.RoleClient, Branch: "bo", StartedAt: time.Now().UTC(), DevURL: siteURL,
	}); err != nil {
		t.Fatal(err)
	}
	marker, live := session.LiveHere(pin)
	if !live || marker.DevURL != siteURL {
		t.Fatalf("fixture: club site would not print %s (live=%v, %q)", siteURL, live, marker.DevURL)
	}

	cp := fakeControlPlane(t, controlplane.Session{
		PIN: pin, Generation: 2, Status: "live",
		SessionKey: sessionnet.NewKey().String(), RelayAddr: closedAddr(t),
		Endpoints: map[string]controlplane.Endpoint{
			controlplane.EndpointDev: {URL: sessionnet.FormatURL(pin, "dev", "")},
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	all := monitor.Snapshot(ctx, home, cp.URL)
	if len(all) != 1 {
		t.Fatalf("snapshot = %d sessions, want 1", len(all))
	}
	if got := all[0].DevURL; got != siteURL {
		t.Fatalf("club monitor shows dev %q but club site shows %q — they must agree. "+
			"A forwarder opened by monitor's own process dies when monitor exits.", got, siteURL)
	}
	if strings.Contains(all[0].Note, "control") {
		t.Fatalf("fixture: monitor could not read the fake control plane: %s", all[0].Note)
	}
}
