package devserver_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func portsSeen(t *testing.T, path string) []int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []int
	for _, f := range strings.Fields(string(b)) {
		n, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("the child saw PORT=%q", f)
		}
		out = append(out, n)
	}
	return out
}

func TestALaptopSessionDevServerRunsOnAClubPickedPortAndKeepsIt(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "ports.out")
	s := &devserver.Supervisor{
		WorkDir: dir,
		Command: []string{"sh", "-c", "echo \"$PORT\" >> ports.out; while true; do sleep 0.05; done"},
		Logs:    &devserver.LogBuffer{},
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Stop() })
	waitFor(t, 5*time.Second, func() bool { return len(portsSeen(t, out)) == 1 }, "the dev command never ran")
	first := portsSeen(t, out)[0]
	if first == devserver.DefaultPort {
		t.Fatalf("the session's dev server was handed PORT=%d — on a laptop that is the member's own branch's port", first)
	}
	if first < 10000 || first > 65000 {
		t.Fatalf("the session's dev server was handed PORT=%d, want a club-picked port in 10000–65000", first)
	}

	if err := s.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool { return len(portsSeen(t, out)) == 2 }, "the dev command was not restarted")
	if again := portsSeen(t, out)[1]; again != first {
		t.Fatalf("a restart moved the session's dev server from port %d to %d — the splice and `club site` must stay put", first, again)
	}
}

func TestABoxSessionDevServerKeepsTheStandardPort(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "ports.out")
	s := &devserver.Supervisor{
		WorkDir:   dir,
		Command:   []string{"sh", "-c", "echo \"$PORT\" >> ports.out"},
		Logs:      &devserver.LogBuffer{},
		FixedPort: devserver.DefaultPort,
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(portsSeen(t, out)) == 1 }, "the dev command never ran")
	if got := portsSeen(t, out)[0]; got != devserver.DefaultPort {
		t.Fatalf("a box's dev server was handed PORT=%d, want %d", got, devserver.DefaultPort)
	}
}

func TestTheSpliceFollowsTheSupervisedServerNotWhateverIsOnItsOldPort(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()

	main := fakeDevServer(t, "canonical main")
	var current atomic.Int64
	current.Store(int64(main))
	h, err := devserver.StartHolder(ctx, devserver.HolderOptions{
		Relay: relay.Addr(), PIN: "fol001", Key: key, Port: func() int { return int(current.Load()) },
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()
	url := devLocalURL(t, ctx, "fol001", relay.Addr(), key)
	if body := get(t, url); !strings.Contains(body, "canonical main") {
		t.Fatalf("GET %s = %q", url, body)
	}

	moved := fakeDevServer(t, "main after the port moved")
	current.Store(int64(moved))
	tr := &http.Transport{DisableKeepAlives: true, DialContext: sessionnet.DialLocalhostAware}
	fresh := &http.Client{Transport: tr}
	resp, err := fresh.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if body := string(b); !strings.Contains(body, "main after the port moved") {
		t.Fatalf("after the supervised server moved port, the site served %q", body)
	}
}

func remoteHolder(t *testing.T, ctx context.Context, relay, pin string, key sessionnet.Key, port int) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{Relay: relay, PIN: pin, Service: "dev", Key: key})
	if err != nil {
		cancel()
		t.Fatalf("remote holder: %v", err)
	}
	var mu sync.Mutex
	conns := map[net.Conn]struct{}{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns[c] = struct{}{}
			mu.Unlock()
			go func() {
				defer c.Close()
				up, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
				if err != nil {
					return
				}
				defer up.Close()
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(up, c); done <- struct{}{} }()
				go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
				<-done
			}()
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			_ = ln.Close()
			mu.Lock()
			for c := range conns {
				_ = c.Close()
			}
			mu.Unlock()
		})
	}
}

func waitForBody(t *testing.T, url, want string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var body string
	for time.Now().Before(deadline) {
		if body = tryGet(url); strings.Contains(body, want) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("%s never served %q; last answer %q", url, want, body)
}

func TestTheSiteURLKeepsWorkingAsTheDevLeaseMovesOntoAndOffThisMachine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	const pin = "mov001"

	stopRemote := remoteHolder(t, ctx, relay.Addr(), pin, key, fakeDevServer(t, "main on another machine"))
	url := devLocalURL(t, ctx, pin, relay.Addr(), key)
	waitForBody(t, url, "main on another machine")

	stopRemote()
	here, err := devserver.StartHolder(ctx, devserver.HolderOptions{
		Relay: relay.Addr(), PIN: pin, Key: key, LocalPort: fakeDevServer(t, "main on this machine"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if again := devLocalURL(t, ctx, pin, relay.Addr(), key); again != url {
		t.Fatalf("the site URL moved when the lease came here: %q → %q", url, again)
	}
	waitForBody(t, url, "main on this machine")

	_ = here.Close()
	stopRemote = remoteHolder(t, ctx, relay.Addr(), pin, key, fakeDevServer(t, "main back elsewhere"))
	defer stopRemote()
	waitForBody(t, url, "main back elsewhere")
}

func TestTheSiteURLSurvivesAClubRestartEvenAfterItsFirstChoiceWasTaken(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	const pin = "rst001"

	first := devLocalURL(t, ctx, pin, relay.Addr(), key)
	_, firstPort, _ := net.SplitHostPort(strings.TrimPrefix(first, "http://"))
	sessionnet.CloseForwarders()

	var blocker net.Listener
	waitFor(t, 5*time.Second, func() bool {
		var err error
		blocker, err = net.Listen("tcp", net.JoinHostPort("127.0.0.1", firstPort))
		return err == nil
	}, "the closed forwarder never let go of its port")
	opened := devLocalURL(t, ctx, pin, relay.Addr(), key)
	if opened == first {
		t.Fatalf("fixture: the forwarder reused %s while it was taken", firstPort)
	}
	_ = blocker.Close()
	sessionnet.CloseForwarders()
	_, openedPort, _ := net.SplitHostPort(strings.TrimPrefix(opened, "http://"))
	waitFor(t, 5*time.Second, func() bool {
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", openedPort))
		if err != nil {
			return false
		}
		_ = ln.Close()
		return true
	}, "the closed forwarder never let go of its port")

	if again := devLocalURL(t, ctx, pin, relay.Addr(), key); again != opened {
		t.Fatalf("after club restarted, the site moved from %s (the tab people have open) to %s", opened, again)
	}
}
