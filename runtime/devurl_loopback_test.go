package runtime_test

import (
	"context"
	"net"
	"strconv"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"github.com/nwylynko/clubhouse-cli/runtime"
)

func TestTheHostsOwnDevURLIsLoopbackEvenWhenTheSessionPublishesABrowserURL(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	checkOwnDevURL(t, ln, "http://127.0.0.1:")
}

func TestTheHostsOwnDevURLIsIPv6WhenTheServerListensOnlyThere(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback on this machine: %v", err)
	}
	checkOwnDevURL(t, ln, "http://[::1]:")
}

func checkOwnDevURL(t *testing.T, ln net.Listener, want string) {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	ctx := context.Background()
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	defer devserver.SetTestLocalPort(port)()

	cp := fakecontrol.Start(t)
	client := controlplane.NewClient(cp.URL)
	if _, err := client.Claim(ctx, controlplane.ClaimRequest{PIN: "rtloop"}); err != nil {
		t.Fatal(err)
	}
	r := &runtime.Reconciler{WorkDir: t.TempDir(), Control: client, PIN: "rtloop", Generation: 1, SessionNetwork: true}
	r.SetSessionDev("http://rtloop.club.localhost:"+strconv.Itoa(port), "")
	r.AnnounceDev(ctx)

	if got, want := r.DevURL(), want+strconv.Itoa(port); got != want {
		t.Fatalf("the host's own dev URL (what its error-watcher probes) is %q, want %q", got, want)
	}
}
