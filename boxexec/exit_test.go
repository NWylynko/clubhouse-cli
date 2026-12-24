package boxexec_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/boxexec"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

const promptly = 5 * time.Second

func boxDialer(t *testing.T, ctx context.Context, pin string) *sessionnet.Dialer {
	t.Helper()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{
		Relay: relay.Addr(), PIN: pin, Key: key, WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return &sessionnet.Dialer{Relay: relay.Addr(), PIN: pin, Key: key}
}

func openStdin(t *testing.T) *io.PipeReader {
	t.Helper()
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	return r
}

type runResult struct {
	code int
	err  error
}

func runWithin(t *testing.T, limit time.Duration, run func() (int, error)) runResult {
	t.Helper()
	done := make(chan runResult, 1)
	go func() {
		code, err := run()
		done <- runResult{code, err}
	}()
	select {
	case r := <-done:
		return r
	case <-time.After(limit):
		t.Fatalf("still attached %s after the remote command finished", limit)
		return runResult{}
	}
}

func readRemoteMsg(r io.Reader) (byte, []byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	frame := make([]byte, binary.BigEndian.Uint32(hdr[:]))
	if _, err := io.ReadFull(r, frame); err != nil {
		return 0, nil, err
	}
	if frame[0] == 0x20 {
		return readRemoteMsg(r)
	}
	return frame[0], frame[1:], nil
}

func TestRunReturnsTheExitCodeWhileItsStdinStaysOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := &boxexec.Client{Dialer: boxDialer(t, ctx, "exit01")}
	stdin := openStdin(t)

	var out bytes.Buffer
	r := runWithin(t, promptly, func() (int, error) {
		return client.Run(ctx, []string{"sh", "-c", "seq 1 20000; echo last; exit 42"}, stdin, &out, io.Discard)
	})
	var exitErr *boxexec.ExitError
	if !errors.As(r.err, &exitErr) || r.code != 42 || exitErr.Code != 42 {
		t.Fatalf("code %d err %v, want exit status 42", r.code, r.err)
	}
	if got := strings.Fields(out.String()); len(got) != 20001 || got[20000] != "last" {
		t.Fatalf("output cut off: %d lines, want 20001", len(got))
	}
}

func TestTheBoxSendsTheExitStatusWhileStdinStaysOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := boxDialer(t, ctx, "exit02").Dial(ctx, boxexec.Service)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if err := writeRun(conn, []string{"sh", "-c", "exit 7"}); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(promptly))
	typ, body, err := readRemoteMsg(conn)
	if err != nil {
		t.Fatalf("no exit status while stdin was open: %v", err)
	}
	if typ != 0x12 || binary.BigEndian.Uint32(body) != 7 {
		t.Fatalf("message %#x %v, want exit status 7", typ, body)
	}
}

func TestTheClientReturnsOnTheExitStatusWhileStdinStaysOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "exit03", Service: boxexec.Service, Key: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, _, err := readRemoteMsg(conn); err != nil {
			return
		}
		_ = writeMsg(conn, 0x12, []byte{0, 0, 0, 9})
		_, _ = io.Copy(io.Discard, conn)
	}()

	client := &boxexec.Client{Dialer: &sessionnet.Dialer{Relay: relay.Addr(), PIN: "exit03", Key: key}}
	stdin := openStdin(t)
	r := runWithin(t, promptly, func() (int, error) {
		return client.Run(ctx, []string{"true"}, stdin, io.Discard, io.Discard)
	})
	if r.code != 9 {
		t.Fatalf("code %d err %v, want 9", r.code, r.err)
	}
}

func TestPipedInputArrivesCompletely(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client := &boxexec.Client{Dialer: boxDialer(t, ctx, "exit04")}
	input := make([]byte, 8<<20)
	rand.New(rand.NewSource(1)).Read(input)

	var out bytes.Buffer
	if _, err := client.Run(ctx, []string{"sh", "-c", "sleep 0.3; cat"}, bytes.NewReader(input), &out, io.Discard); err != nil {
		t.Fatalf("run: %v", err)
	}
	if sha256.Sum256(out.Bytes()) != sha256.Sum256(input) {
		t.Fatalf("%d of %d bytes came back, or they changed on the way", out.Len(), len(input))
	}
}

type endlessInput struct{}

func (endlessInput) Read(p []byte) (int, error) { return len(p), nil }

func TestRunFinishesWhileInputIsStillPouringIn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client := &boxexec.Client{Dialer: boxDialer(t, ctx, "exit05")}
	for i := 0; i < 20; i++ {
		var out bytes.Buffer
		r := runWithin(t, promptly, func() (int, error) {
			return client.Run(ctx, []string{"sh", "-c", "head -c 100000 >/dev/null; seq 1 20000; exit 3"}, endlessInput{}, &out, io.Discard)
		})
		if r.code != 3 {
			t.Fatalf("run %d: code %d err %v, want 3", i, r.code, r.err)
		}
		if got := len(strings.Fields(out.String())); got != 20000 {
			t.Fatalf("run %d: %d lines, want 20000", i, got)
		}
	}
}

func TestACommandThatClosesItsStdinKeepsRunning(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := &boxexec.Client{Dialer: boxDialer(t, ctx, "exit06")}
	var out bytes.Buffer
	_, err := client.Run(ctx, []string{"sh", "-c", "exec 0<&-; sleep 0.5; echo done"},
		bytes.NewReader(make([]byte, 1<<20)), &out, io.Discard)
	if err != nil || strings.TrimSpace(out.String()) != "done" {
		t.Fatalf("out %q err %v, want the command to finish", out.String(), err)
	}
}

func TestDisconnectingMidCommandStopsIt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := boxDialer(t, ctx, "exit07").Dial(ctx, boxexec.Service)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeRun(conn, []string{"sh", "-c", "echo $$; exec sleep 60"}); err != nil {
		t.Fatal(err)
	}
	_, body, err := readRemoteMsg(conn)
	if err != nil {
		t.Fatal(err)
	}
	pid := strings.TrimSpace(string(body))
	_ = conn.Close()
	deadline := time.Now().Add(promptly)
	for signalZero(pid) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process %s outlived its client", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestACommandThatCannotStartReportsWhyWithStdinOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := &boxexec.Client{Dialer: boxDialer(t, ctx, "exit08")}
	for name, stdin := range map[string]io.Reader{"idle": openStdin(t), "busy": endlessInput{}} {
		r := runWithin(t, promptly, func() (int, error) {
			return client.Run(ctx, []string{"no-such-command-here"}, stdin, io.Discard, io.Discard)
		})
		if r.err == nil || !strings.Contains(r.err.Error(), "no-such-command-here") {
			t.Fatalf("%s: err %v, want the reason it could not start", name, r.err)
		}
	}
}
