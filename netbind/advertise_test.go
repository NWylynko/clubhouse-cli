package netbind_test

import (
	"net"
	"strconv"
	"testing"

	"github.com/nwylynko/clubhouse-cli/netbind"
)

func TestAdvertiseOverrideBindsAllAndPublishesTheBoxAddress(t *testing.T) {
	t.Setenv("CLUB_ADVERTISE", "100.103.3.33")

	ln, host, err := netbind.ListenAdvertise("auto", 0)
	if err != nil {
		t.Fatalf("listen with an advertise override: %v", err)
	}
	defer ln.Close()

	if host != "100.103.3.33" {
		t.Fatalf("advertised %q, want the box address it was handed", host)
	}
	if got := ln.Addr().(*net.TCPAddr).IP; !got.IsUnspecified() {
		t.Fatalf("bound %s — docker forwards to 0.0.0.0, so anything narrower is unreachable", got)
	}
}

func TestAdvertiseOverrideHonoursAFixedPort(t *testing.T) {
	t.Setenv("CLUB_ADVERTISE", "100.103.3.33")

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	want := probe.Addr().(*net.TCPAddr).Port
	probe.Close()

	ln, host, err := netbind.ListenAdvertise("", want)
	if err != nil {
		t.Fatalf("listen on the published port: %v", err)
	}
	defer ln.Close()

	if got := ln.Addr().(*net.TCPAddr).Port; got != want {
		t.Fatalf("bound port %d, want the published %d", got, want)
	}
	if host != "100.103.3.33" {
		t.Fatalf("advertised %q", host)
	}
	_ = strconv.Itoa(want)
}

func TestWithoutOverrideListenAdvertiseIsUnchanged(t *testing.T) {
	t.Setenv("CLUB_ADVERTISE", "")

	ln, host, err := netbind.ListenAdvertise("", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if host != "127.0.0.1" {
		t.Fatalf("advertised %q, want 127.0.0.1", host)
	}
	if got := ln.Addr().(*net.TCPAddr).IP.String(); got != "127.0.0.1" {
		t.Fatalf("bound %s, want 127.0.0.1", got)
	}
}
