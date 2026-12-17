package netbind_test

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/netbind"
)

func TestLoopbackDefault(t *testing.T) {
	ln, host, err := netbind.ListenMode("")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if host != "127.0.0.1" {
		t.Fatalf("advertise host = %q, want 127.0.0.1", host)
	}
	if got := ln.Addr().(*net.TCPAddr).IP.String(); got != "127.0.0.1" {
		t.Fatalf("bound to %q, want 127.0.0.1", got)
	}
}

func TestRoutableModeAdvertisesReachableAddress(t *testing.T) {
	if _, err := netbind.RoutableIP(); err != nil {
		t.Skip("no routable interface on this machine:", err)
	}

	ln, host, err := netbind.ListenMode("auto")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if host == "127.0.0.1" || strings.HasPrefix(host, "0.0.0.0") {
		t.Fatalf("auto mode advertised a non-routable host %q", host)
	}
	if bound := ln.Addr().(*net.TCPAddr).IP.String(); bound != host {
		t.Fatalf("bound %q, advertised %q — auto binds the single interface it names, not a wildcard", bound, host)
	}

	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "reachable")
	})}
	go srv.Serve(ln)
	defer srv.Close()

	port := ln.Addr().(*net.TCPAddr).Port
	url := "http://" + net.JoinHostPort(host, itoa(port)) + "/"
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Get(url)
	if err != nil {
		t.Fatalf("dialing advertised address %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "reachable" {
		t.Fatalf("body = %q, want reachable", body)
	}
	t.Logf("server reachable at advertised address %s (no bind knob)", url)
}

func TestAutoModePicksARoutableAddress(t *testing.T) {
	if _, tsErr := netbind.TailscaleIP(); tsErr != nil {
		if _, lanErr := netbind.LANIP(); lanErr != nil {
			t.Skip("no routable interface on this machine:", lanErr)
		}
	}
	ln, host, err := netbind.ListenMode("auto")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if host == "" || strings.HasPrefix(host, "127.") || host == "localhost" {
		t.Fatalf("auto mode advertised non-routable host %q", host)
	}
	if ts, err := netbind.TailscaleIP(); err == nil && host != ts {
		t.Fatalf("auto mode advertised %q, want the Tailscale address %q", host, ts)
	}
}

func TestUnknownModeErrors(t *testing.T) {
	for _, m := range []string{"lan", "tailscale", "10.1.2.3", "notanip", "0.0.0.0"} {
		if _, _, err := netbind.ListenMode(m); err == nil {
			t.Errorf("ListenMode(%q) succeeded; want error (only auto and loopback remain)", m)
		}
	}
}

func TestBindEnvIsNotRead(t *testing.T) {
	t.Setenv("CLUB_"+"BIND", "lan")
	ln, host, err := netbind.ListenMode("")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if host != "127.0.0.1" {
		t.Fatalf("empty mode with stale "+"CLUB_"+"BIND"+"=lan advertised %q; env must not be read", host)
	}
}

func TestLoopbackURLDetection(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"http://127.0.0.1:55180/canonical.git", true},
		{"http://localhost:7777", true},
		{"http://[::1]:7777", true},
		{"http://100.103.3.33:7777", false},
		{"http://192.168.1.5:55180/canonical.git", false},
		{"http://remote-box:7777", false},
		{"", false},
	} {
		if got := netbind.LoopbackURL(tc.url); got != tc.want {
			t.Errorf("LoopbackURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestBindForControlUpgradesForRemoteControlPlane(t *testing.T) {
	if _, err := netbind.RoutableIP(); err != nil {
		t.Skip("no routable interface on this machine:", err)
	}
	t.Setenv("CLUB_"+"BIND", "")
	if got := netbind.BindForControl("http://remote-box:7777"); got != "auto" {
		t.Errorf("remote control plane → bind %q, want auto", got)
	}
	if got := netbind.BindForControl("http://127.0.0.1:7777"); got != "" {
		t.Errorf("local control plane → bind %q, want the loopback default", got)
	}
	if got := netbind.BindForControl(""); got != "" {
		t.Errorf("unknown control plane → bind %q, want the loopback default", got)
	}
	t.Setenv("CLUB_"+"BIND", "lan")
	if got := netbind.BindForControl("http://remote-box:7777"); got != "auto" {
		t.Errorf("stale "+"CLUB_"+"BIND"+" must not win: got %q, want auto", got)
	}
	if got := netbind.BindForControl("http://127.0.0.1:7777"); got != "" {
		t.Errorf("stale "+"CLUB_"+"BIND"+" must not win on local CP: got %q", got)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [6]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
