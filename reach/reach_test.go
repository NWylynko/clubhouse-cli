package reach_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/reach"
)

func TestAServiceNobodyHasPublishedIsNotUnreachable(t *testing.T) {
	client := controlplane.NewClient("http://127.0.0.1:1")
	ctx := context.Background()

	bare := controlplane.Session{PIN: "kx7m2p"}
	if got := reach.ProbeSessionService(ctx, client, bare, bare.PIN, reach.ServiceGit); got.Published {
		t.Fatalf("a session with no git endpoint reported one as published: %+v", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	up := controlplane.Session{PIN: "kx7m2p", Endpoints: map[string]controlplane.Endpoint{
		controlplane.EndpointGit: {URL: srv.URL + "/canonical.git"},
	}}
	got := reach.ProbeSessionService(ctx, client, up, up.PIN, reach.ServiceGit)
	if !got.Published || !got.Reachable {
		t.Fatalf("a live git endpoint probed as %+v", got)
	}

	dead := controlplane.Session{PIN: "kx7m2p", Endpoints: map[string]controlplane.Endpoint{
		controlplane.EndpointGit: {URL: "http://127.0.0.1:1/canonical.git"},
	}}
	got = reach.ProbeSessionService(ctx, client, dead, dead.PIN, reach.ServiceGit)
	if !got.Published {
		t.Fatalf("a published-but-dead endpoint was reported as never published: %+v", got)
	}
	if got.Reachable {
		t.Fatalf("nothing is listening on port 1: %+v", got)
	}
}

func TestTheSiteProbesUpOnAMachineWhoseDNSDoesNotResolveLocalhostNames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	site := "http://kx7m2p.club.localhost:" + port
	if !reach.ProbeHTTP(context.Background(), site) {
		t.Fatalf("`club monitor` probed %s as down while it answers on loopback — club must map *.localhost to loopback itself (RFC 6761), not ask the system resolver", site)
	}
}
