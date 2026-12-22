package flows_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

const devServeEnv = "CLUB_FLOWS_DEV_SERVE"

func serveDev() {
	addr := "127.0.0.1:" + os.Getenv("PORT")
	fmt.Println("dev server listening on http://" + addr)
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
	before, _ := cp.Session(pin)

	writeFile(t, filepath.Join(ana.work(pin), "index.html"), "ana's unsynced change\n")
	first := ana.start(ana.work(pin), "dev")
	url := devURL(t, first)
	if got := body(url); !strings.Contains(got, "ana's unsynced change") {
		t.Fatalf("club dev at %s serves %q, want ana's unsynced change\n%s", url, got, first.output())
	}
	if !strings.Contains(first.output(), "club: installing dependencies (echo x >> ../install-count)") {
		t.Fatalf("club dev should say it installs dependencies:\n%s", first.output())
	}

	second := ana.start(ana.work(pin), "dev")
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

	after, _ := cp.Session(pin)
	if fmt.Sprint(after.Endpoints) != fmt.Sprint(before.Endpoints) || fmt.Sprint(after.Leases) != fmt.Sprint(before.Leases) {
		t.Fatalf("club dev changed the session:\nendpoints %v -> %v\nleases %v -> %v", before.Endpoints, after.Endpoints, before.Leases, after.Leases)
	}
	for _, e := range after.Endpoints {
		if strings.Contains(e.URL, strings.TrimPrefix(url, "http://localhost")) {
			t.Fatalf("the session publishes club dev's port: %v", after.Endpoints)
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

func TestClubDevOutsideASessionSaysWhatToDo(t *testing.T) {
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
