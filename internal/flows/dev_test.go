package flows_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

const devServeEnv = "CLUB_FLOWS_DEV_SERVE"

const devServeIPv6Env = "CLUB_FLOWS_DEV_SERVE_IPV6"

func serveDev() {
	addr := "127.0.0.1:" + os.Getenv("PORT")
	said := addr
	if port := os.Getenv(devServeIPv6Env); port != "" {
		if port == "PORT" {
			port = os.Getenv("PORT")
		}
		addr, said = "[::1]:"+port, "localhost:"+port
	}
	fmt.Println("dev server listening on http://" + said)
	err := http.ListenAndServe(addr, http.FileServer(http.Dir(".")))
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

var devURLLine = regexp.MustCompile(`(?m)^http://localhost:(\d+)$`)

func devURL(t *testing.T, d *daemon) string {
	t.Helper()
	var url string
	waitFor(t, "club dev to print its URL", time.Minute, func() bool {
		if d.exited() {
			t.Fatalf("club dev exited: %v\n%s", d.err, d.output())
		}
		if m := devURLLine.FindStringSubmatch(d.output()); m != nil {
			url = m[0]
		}
		return url != ""
	})
	return url
}

func body(url string) string {
	r, err := http.Get(url + "/index.html")
	if err != nil {
		return err.Error()
	}
	defer r.Body.Close() //nolint:errcheck
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func withShell(m *machine) {
	m.env = append(m.env, "PATH=/usr/bin:/bin")
}

func TestClubDevServesYourUnsyncedChangesAndLeavesTheSessionAlone(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	withShell(host)
	withShell(ana)
	run, _ := json.Marshal(map[string]string{
		"install": "echo x >> ../install-count",
		"dev":     devServeEnv + "=1 '" + os.Args[0] + "'",
	})
	repo := newRepo(t, map[string]string{
		"index.html":     "main page\n",
		".club/run.json": string(run),
	})
	pin, _ := share(t, host, repo)
	join(t, cp, host, ana, pin)
	var site string
	waitFor(t, "the session's site to serve main", 2*time.Minute, func() bool {
		out, err := ana.club(ana.home, "site", "--plain", "--pin", pin)
		site = strings.TrimSpace(out)
		return err == nil && strings.HasPrefix(site, "http") && strings.Contains(body(site), "main page")
	})
	before, _ := cp.Session(pin)

	var calls atomic.Int64
	recorder := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		t.Errorf("club dev called the control plane: %s %s", r.Method, r.URL.Path)
		http.Error(w, "club dev must not call the control plane", http.StatusTeapot)
	}))
	defer recorder.Close()
	dev := *ana
	dev.env = append(slices.Clone(ana.env), "CLUB_CONTROL="+recorder.URL)

	writeFile(t, filepath.Join(ana.work(pin), "index.html"), "ana's unsynced change\n")
	first := dev.start(ana.work(pin), "dev")
	url := devURL(t, first)
	if got := body(url); !strings.Contains(got, "ana's unsynced change") {
		t.Fatalf("club dev at %s serves %q, want ana's unsynced change\n%s", url, got, first.output())
	}
	if !strings.Contains(first.output(), "club: installing dependencies (echo x >> ../install-count)") {
		t.Fatalf("club dev should say it installs dependencies:\n%s", first.output())
	}

	second := dev.start(ana.work(pin), "dev")
	url2 := devURL(t, second)
	if url2 == url {
		t.Fatalf("two club dev runs both use %s", url)
	}
	if strings.Contains(second.output(), "installing") {
		t.Fatalf("the second club dev installed again with nothing changed:\n%s", second.output())
	}
	if b, _ := os.ReadFile(filepath.Join(ana.work(pin), "..", "install-count")); strings.Count(string(b), "x") != 1 {
		t.Fatalf("install ran %d times, want once", strings.Count(string(b), "x"))
	}

	if out, _ := ana.club(ana.home, "site", "--plain", "--pin", pin); strings.TrimSpace(out) != site {
		t.Fatalf("the session's site moved from %s to %q while club dev ran", site, out)
	}
	if got := body(site); !strings.Contains(got, "main page") {
		t.Fatalf("while club dev ran, the session's site %s served %q, want main", site, got)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("club dev made %d control-plane calls", n)
	}
	after, _ := cp.Session(pin)
	if b, a := sessionShape(before), sessionShape(after); a != b {
		t.Fatalf("club dev changed the session:\n%s\n->\n%s", b, a)
	}
	for _, devPort := range []string{strings.TrimPrefix(url, "http://localhost:"), strings.TrimPrefix(url2, "http://localhost:")} {
		for _, e := range after.Endpoints {
			if strconv.Itoa(e.Port) == devPort || strings.HasSuffix(e.URL, ":"+devPort) {
				t.Fatalf("the session publishes club dev's port %s: %v", devPort, after.Endpoints)
			}
		}
	}

	for _, d := range []*daemon{first, second} {
		if err := d.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case <-d.done:
		case <-time.After(30 * time.Second):
			t.Fatalf("club dev did not stop on SIGTERM:\n%s", d.output())
		}
		if d.err != nil {
			t.Fatalf("club dev stopped by SIGTERM exited with %v:\n%s", d.err, d.output())
		}
	}
	waitFor(t, "the dev servers to stop", 10*time.Second, func() bool {
		_, e1 := http.Get(url)
		_, e2 := http.Get(url2)
		return e1 != nil && e2 != nil
	})
}

func ipv6LoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback on this machine: %v", err)
	}
	defer ln.Close() //nolint:errcheck
	return ln.Addr().(*net.TCPAddr).Port
}

func TestADevServerOnIPv6LocalhostOnlyIsServedAndShown(t *testing.T) {
	t.Parallel()
	ignored := ipv6LoopbackPort(t)
	cp := fakecontrol.Start(t)
	cp.UseRelay()
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	withShell(host)
	withShell(ana)
	runFile := func(port string) string {
		b, _ := json.Marshal(map[string]string{
			"dev": devServeEnv + "=1 " + devServeIPv6Env + "=" + port + " '" + os.Args[0] + "'",
		})
		return string(b)
	}
	pin, _ := share(t, host, newRepo(t, map[string]string{"index.html": "main page\n", ".club/run.json": runFile("PORT")}))
	join(t, cp, host, ana, pin)

	writeFile(t, filepath.Join(ana.work(pin), "index.html"), "ana's unsynced change\n")
	writeFile(t, filepath.Join(ana.work(pin), ".club", "run.json"), runFile(strconv.Itoa(ignored)))
	dev := ana.start(ana.work(pin), "dev")
	url := devURL(t, dev)
	if want := "http://localhost:" + strconv.Itoa(ignored); url != want {
		t.Errorf("club dev printed %s, want %s", url, want)
	}
	if !strings.Contains(dev.output(), "ignored PORT=") {
		t.Errorf("club dev should say the server ignored PORT:\n%s", dev.output())
	}
	if got := body(url); !strings.Contains(got, "ana's unsynced change") {
		t.Errorf("club dev at %s serves %q", url, got)
	}

	var site, got string
	waitFor(t, "ana to open the session's site", time.Minute, func() bool {
		out, err := ana.club(ana.home, "site", "--plain", "--pin", pin)
		site = strings.TrimSpace(out)
		if err != nil || !strings.HasPrefix(site, "http") {
			return false
		}
		got = body(site)
		return strings.Contains(got, "main page")
	})
}

func TestClubDevOutsideASessionSaysWhatToDo(t *testing.T) {
	t.Parallel()
	cp := fakecontrol.Start(t)
	m := newMachine(t, cp, "solo")
	out, err := m.club(t.TempDir(), "dev")
	if err == nil {
		t.Fatalf("club dev outside a session exited 0:\n%s", out)
	}
	for _, want := range []string{"isn't in one", "club open", "club join <pin>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("club dev outside a session should say %q:\n%s", want, out)
		}
	}
}

func sessionShape(s controlplane.Session) string {
	var lines []string
	for kind, e := range s.Endpoints {
		lines = append(lines, fmt.Sprintf("endpoint %s %s %s:%d %s %s", kind, e.URL, e.Host, e.Port, e.Source, e.Direct))
	}
	for svc, l := range s.Leases {
		lines = append(lines, fmt.Sprintf("lease %s %s %s %s %d", svc, l.Owner, l.OwnerName, l.Machine, l.Generation))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}
