package boxexec_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/boxexec"
)

// A shell with a child and a grandchild that ignores SIGTERM, as `npm run dev` can have.
func familyCommand(dir string) []string {
	return []string{"sh", "-c", `echo $$ > "$0/parent"
sh -c 'trap "" TERM; echo $$ > "$0/grandchild"; while :; do sleep 0.2; done' "$0" &
echo $! > "$0/child"
wait`, dir}
}

func familyPIDs(t *testing.T, dir string) []string {
	t.Helper()
	var pids []string
	deadline := time.Now().Add(10 * time.Second)
	for _, name := range []string{"parent", "child", "grandchild"} {
		for {
			b, _ := os.ReadFile(filepath.Join(dir, name))
			if pid := strings.TrimSpace(string(b)); pid != "" {
				pids = append(pids, pid)
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the %s never started", name)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	t.Cleanup(func() {
		for _, pid := range pids {
			_ = exec.Command("kill", "-9", pid).Run()
		}
	})
	return pids
}

func allStopWithin(t *testing.T, limit time.Duration, pids []string) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for _, pid := range pids {
		for signalZero(pid) == nil {
			if time.Now().After(deadline) {
				t.Fatalf("process %s is still running on the box %s after its client left", pid, limit)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

const treeStops = 15 * time.Second

func TestCancellingRunReturnsAndStopsEverythingTheCommandStarted(t *testing.T) {
	t.Parallel()
	for name, stdin := range map[string]func(*testing.T) io.Reader{
		"no stdin":                  func(*testing.T) io.Reader { return nil },
		"stdin at its end":          func(*testing.T) io.Reader { return strings.NewReader("") },
		"idle terminal":             func(t *testing.T) io.Reader { return openStdin(t) },
		"input the command ignores": func(*testing.T) io.Reader { return endlessInput{} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			client := &boxexec.Client{Dialer: boxDialer(t, ctx, "stop01")}
			dir := t.TempDir()
			runCtx, interrupt := context.WithCancel(ctx)
			defer interrupt()
			done := make(chan error, 1)
			go func() {
				_, err := client.Run(runCtx, familyCommand(dir), stdin(t), io.Discard, io.Discard)
				done <- err
			}()
			pids := familyPIDs(t, dir)
			time.Sleep(300 * time.Millisecond)
			interrupt()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("err %v, want context canceled", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("still attached 3s after it was cancelled")
			}
			allStopWithin(t, treeStops, pids)
		})
	}
}

type blockedOutput struct{ release chan struct{} }

func (b blockedOutput) Write(p []byte) (int, error) {
	<-b.release
	return len(p), nil
}

func TestCancellingRunReturnsWhileItsOutputIsBlocked(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client := &boxexec.Client{Dialer: boxDialer(t, ctx, "stop02")}
	out := blockedOutput{make(chan struct{})}
	defer close(out.release)
	runCtx, interrupt := context.WithCancel(ctx)
	time.AfterFunc(500*time.Millisecond, interrupt)
	runWithin(t, promptly, func() (int, error) {
		return client.Run(runCtx, []string{"yes"}, nil, out, io.Discard)
	})
}

func TestDisconnectingAfterStdinEndedStopsEverythingTheCommandStarted(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, err := boxDialer(t, ctx, "stop03").Dial(ctx, boxexec.Service)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := writeRun(conn, familyCommand(dir)); err != nil {
		t.Fatal(err)
	}
	if err := writeStdinEOF(conn); err != nil {
		t.Fatal(err)
	}
	pids := familyPIDs(t, dir)
	_ = conn.Close()
	allStopWithin(t, treeStops, pids)
}

// frozenConn stops carrying anything without closing, like a laptop whose lid shut.
type frozenConn struct {
	net.Conn
	frozen chan struct{}
}

func (c *frozenConn) isFrozen() bool {
	select {
	case <-c.frozen:
		return true
	default:
		return false
	}
}

func (c *frozenConn) Write(p []byte) (int, error) {
	if c.isFrozen() {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

func (c *frozenConn) Close() error {
	if c.isFrozen() {
		return nil
	}
	return c.Conn.Close()
}

func TestAClientThatVanishesSilentlyStopsTheCommand(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	d := boxDialer(t, ctx, "stop04")
	frozen := make(chan struct{})
	var mu sync.Mutex
	var raw []net.Conn
	d.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		raw = append(raw, c)
		mu.Unlock()
		return &frozenConn{Conn: c, frozen: frozen}, nil
	}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range raw {
			_ = c.Close()
		}
	})
	dir := t.TempDir()
	go func() {
		_, _ = (&boxexec.Client{Dialer: d}).Run(ctx, familyCommand(dir), nil, io.Discard, io.Discard)
	}()
	pids := familyPIDs(t, dir)
	time.Sleep(5 * time.Second)
	for _, pid := range pids {
		if signalZero(pid) != nil {
			t.Fatalf("process %s was stopped while its client was still there", pid)
		}
	}
	close(frozen)
	allStopWithin(t, treeStops, pids)
}

func TestAnOlderClientThatNeverAnswersKeepsItsCommand(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := boxDialer(t, ctx, "stop05").Dial(ctx, boxexec.Service)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := writeRun(conn, []string{"sh", "-c", "sleep 4; echo done"}); err != nil {
		t.Fatal(err)
	}
	typ, body, err := readRemoteMsg(conn)
	if err != nil || typ != 0x10 || strings.TrimSpace(string(body)) != "done" {
		t.Fatalf("message %#x %q err %v, want the command's output", typ, body, err)
	}
}

func TestWhatACommandLeavesInTheBackgroundOutlivesItsOwnExit(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := &boxexec.Client{Dialer: boxDialer(t, ctx, "stop06")}
	var out bytes.Buffer
	if _, err := client.Run(ctx, []string{"sh", "-c", "sleep 60 >/dev/null 2>&1 </dev/null & echo $!"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	pid := strings.TrimSpace(out.String())
	defer exec.Command("kill", "-9", pid).Run() //nolint:errcheck // cleaning up the fixture
	time.Sleep(1500 * time.Millisecond)
	if signalZero(pid) != nil {
		t.Fatalf("background process %s was stopped when its command finished", pid)
	}
}
