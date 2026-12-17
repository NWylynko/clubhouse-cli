package boxexec_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/boxexec"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func startRelay(t *testing.T) *sessionnet.Relay {
	t.Helper()
	r := sessionnet.NewRelay()
	r.AllowUnauthenticated = true
	if err := r.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start relay: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func TestExecStreamsStdoutAndExitStatus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	work := t.TempDir()

	var logged strings.Builder
	logx.SetOutput(&logged)
	t.Cleanup(func() { logx.SetOutput(os.Stderr) })

	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{
		Relay: relay.Addr(), PIN: "exec01", Key: key, WorkDir: work,
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	client := &boxexec.Client{Dialer: &sessionnet.Dialer{Relay: relay.Addr(), PIN: "exec01", Key: key}}
	var out bytes.Buffer
	_, err = client.Run(ctx, []string{"sh", "-c", "echo hello-from-box; exit 42"}, nil, &out, io.Discard)
	var exitErr *boxexec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("run: %v", err)
	}
	if exitErr.Code != 42 {
		t.Fatalf("exit code = %d, want 42", exitErr.Code)
	}
	if got := strings.TrimSpace(out.String()); got != "hello-from-box" {
		t.Fatalf("stdout = %q", got)
	}
	log := logged.String()
	if !strings.Contains(log, "exec argv=") || !strings.Contains(log, "hello-from-box") {
		t.Fatalf("boxexec must log argv; got:\n%s", log)
	}
	if !strings.Contains(log, "source=") {
		t.Fatalf("boxexec must log source address; got:\n%s", log)
	}
}

func TestExecRunsInTheBoxWorkTree(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "marker.txt"), []byte("here\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{
		Relay: relay.Addr(), PIN: "exec02", Key: key, WorkDir: work,
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	client := &boxexec.Client{Dialer: &sessionnet.Dialer{Relay: relay.Addr(), PIN: "exec02", Key: key}}
	var out bytes.Buffer
	if _, err := client.Run(ctx, []string{"cat", "marker.txt"}, nil, &out, io.Discard); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "here" {
		t.Fatalf("stdout = %q, want the work-tree file", got)
	}
}

func TestWrongSessionKeyIsRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	work := t.TempDir()

	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{
		Relay: relay.Addr(), PIN: "exec03", Key: key, WorkDir: work,
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	client := &boxexec.Client{Dialer: &sessionnet.Dialer{
		Relay: relay.Addr(), PIN: "exec03", Key: sessionnet.NewKey(),
	}}
	if _, err := client.Run(ctx, []string{"echo", "nope"}, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("a client with the wrong session key must not run commands on the box")
	}
}

func TestConcurrentRunsAreAllowed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	work := t.TempDir()

	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{
		Relay: relay.Addr(), PIN: "exec04", Key: key, WorkDir: work,
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	client := &boxexec.Client{Dialer: &sessionnet.Dialer{Relay: relay.Addr(), PIN: "exec04", Key: key}}
	done := make(chan struct{}, 2)
	var ok atomic.Int32
	go func() {
		var out bytes.Buffer
		_, err := client.Run(ctx, []string{"sh", "-c", "sleep 0.2; echo one"}, nil, &out, io.Discard)
		if err == nil && strings.Contains(out.String(), "one") {
			ok.Add(1)
		}
		done <- struct{}{}
	}()
	go func() {
		var out bytes.Buffer
		_, err := client.Run(ctx, []string{"sh", "-c", "sleep 0.2; echo two"}, nil, &out, io.Discard)
		if err == nil && strings.Contains(out.String(), "two") {
			ok.Add(1)
		}
		done <- struct{}{}
	}()
	<-done
	<-done
	if ok.Load() != 2 {
		t.Fatal("both concurrent runs should succeed")
	}
}

func TestClientDisconnectReapsTheRemoteChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	work := t.TempDir()
	pidFile := filepath.Join(work, "child.pid")

	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{
		Relay: relay.Addr(), PIN: "exec05", Key: key, WorkDir: work,
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	d := &sessionnet.Dialer{Relay: relay.Addr(), PIN: "exec05", Key: key}
	conn, err := d.Dial(ctx, boxexec.Service)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if err := writeRun(conn, []string{"sh", "-c", "echo $$ > " + pidFile + "; sleep 60"}); err != nil {
		t.Fatalf("write run: %v", err)
	}
	_ = writeStdinEOF(conn)
	time.Sleep(200 * time.Millisecond)
	_ = conn.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		pid := strings.TrimSpace(string(b))
		if pid == "" {
			continue
		}
		if err := signalZero(pid); err != nil {
			t.Fatalf("child %s should be gone after disconnect: %v", pid, err)
		}
		return
	}
	t.Fatal("the remote child never wrote its pid")
}

func TestShutdownStopsTheHolder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	work := t.TempDir()
	var shut atomic.Bool

	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{
		Relay: relay.Addr(), PIN: "exec06", Key: key, WorkDir: work,
		OnShutdown: func() { shut.Store(true) },
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	client := &boxexec.Client{Dialer: &sessionnet.Dialer{Relay: relay.Addr(), PIN: "exec06", Key: key}}
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if shut.Load() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("OnShutdown was not called")
}

func writeRun(conn io.Writer, argv []string) error {
	var body []byte
	body = appendU32(body, uint32(len(argv)))
	for _, a := range argv {
		body = appendString(body, a)
	}
	return writeMsg(conn, 0x01, body)
}

func writeStdinEOF(conn io.Writer) error { return writeMsg(conn, 0x04, nil) }

func appendU32(b []byte, v uint32) []byte {
	var buf [4]byte
	putU32(buf[:], v)
	return append(b, buf[:]...)
}

func appendString(b []byte, s string) []byte {
	b = appendU32(b, uint32(len(s)))
	return append(b, s...)
}

func putU32(p []byte, v uint32) {
	p[0] = byte(v >> 24)
	p[1] = byte(v >> 16)
	p[2] = byte(v >> 8)
	p[3] = byte(v)
}

func writeMsg(w io.Writer, typ byte, body []byte) error {
	payload := make([]byte, 1+len(body))
	payload[0] = typ
	copy(payload[1:], body)
	var hdr [4]byte
	putU32(hdr[:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func signalZero(pid string) error {
	cmd := exec.Command("kill", "-0", pid)
	return cmd.Run()
}
