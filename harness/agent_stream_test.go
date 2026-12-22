package harness_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

type gateWriter struct {
	mu   sync.Mutex
	buf  []byte
	gate string
}

func (g *gateWriter) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.buf = append(g.buf, p...)
	if len(g.buf) > 0 {
		_ = os.WriteFile(g.gate, []byte("go\n"), 0o644)
	}
	return len(p), nil
}

func (g *gateWriter) String() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return string(g.buf)
}

func agentScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-agent")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAgentStreamsWhileItRuns(t *testing.T) {
	dir := t.TempDir()
	gate := filepath.Join(dir, "gate")
	w := &gateWriter{gate: gate}

	bin := agentScript(t, "echo scaffolding...; until [ -f gate ]; do :; done; echo done")
	defer harness.StubCodexSandbox("")()
	c := &harness.Client{Name: harness.Codex, Bin: bin}
	if err := c.Agent(context.Background(), dir, "go", w); err != nil {
		t.Fatalf("agent run: %v (output %q)", err, w.String())
	}
	if got := w.String(); got != "scaffolding...\ndone\n" {
		t.Fatalf("streamed output = %q", got)
	}
}

func TestAgentRunsInTheGivenDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "marker.txt"), []byte("here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := &gateWriter{gate: filepath.Join(t.TempDir(), "unused")}
	bin := agentScript(t, "cat marker.txt")
	defer harness.StubCodexSandbox("")()
	c := &harness.Client{Name: harness.Codex, Bin: bin}
	if err := c.Agent(context.Background(), dir, "go", w); err != nil {
		t.Fatalf("agent run: %v", err)
	}
	if w.String() != "here\n" {
		t.Fatalf("ran in the wrong directory; output = %q", w.String())
	}
}
