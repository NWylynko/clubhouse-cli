package boxexec_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/boxexec"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestExecDeliversEveryByteBeforeTheExitStatus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()

	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{
		Relay: relay.Addr(), PIN: "execby", Key: key, WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	client := &boxexec.Client{Dialer: &sessionnet.Dialer{Relay: relay.Addr(), PIN: "execby", Key: key}}

	const lines = 20000
	var out, errb bytes.Buffer
	_, err = client.Run(ctx,
		[]string{"sh", "-c", fmt.Sprintf("seq 1 %d; echo boom 1>&2; exit 42", lines)},
		nil, &out, &errb)

	var exitErr *boxexec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("run: %v", err)
	}
	if exitErr.Code != 42 {
		t.Fatalf("exit code = %d, want 42", exitErr.Code)
	}

	got := strings.Fields(out.String())
	if len(got) != lines {
		t.Fatalf("stdout carried %d lines, want %d — output was closed away before it was drained "+
			"(the exit status arrives regardless, which is what makes this silent)", len(got), lines)
	}
	if got[0] != "1" || got[lines-1] != strconv.Itoa(lines) {
		t.Fatalf("stdout truncated or reordered: first=%q last=%q", got[0], got[lines-1])
	}
	if strings.TrimSpace(errb.String()) != "boom" {
		t.Fatalf("stderr = %q, want \"boom\" — stderr races the same close", errb.String())
	}
}

func TestExecLosesNoOutputAcrossManyRuns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Cleanup(sessionnet.CloseForwarders)
	relay := startRelay(t)
	key := sessionnet.NewKey()

	h, err := boxexec.StartHolder(ctx, boxexec.HolderOptions{
		Relay: relay.Addr(), PIN: "execmn", Key: key, WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer h.Close()

	client := &boxexec.Client{Dialer: &sessionnet.Dialer{Relay: relay.Addr(), PIN: "execmn", Key: key}}
	for i := 0; i < 40; i++ {
		var out bytes.Buffer
		if _, err := client.Run(ctx, []string{"sh", "-c", "echo hello-from-box"}, nil, &out, io.Discard); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if got := strings.TrimSpace(out.String()); got != "hello-from-box" {
			t.Fatalf("run %d lost its output: stdout = %q", i, got)
		}
	}
}
