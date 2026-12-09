package sessionnet

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/logx"
)

func TestAReconnectOverTheSamePathIsNotLoggedAgain(t *testing.T) {
	var buf bytes.Buffer
	prev := logx.SetOutput(&buf)
	defer logx.SetOutput(prev)
	defer logx.SetLevel(logx.SetLevel(logx.LevelInfo))

	for range 3 {
		recordPath("plog12", "git", "relay", "wss://relay.example/plog12/git")
	}
	if n := strings.Count(buf.String(), "connected via"); n != 1 {
		t.Fatalf("three connections over one path logged %d lines, want 1:\n%s", n, buf.String())
	}
	recordPath("plog12", "git", "direct", "10.0.0.5:7000")
	if n := strings.Count(buf.String(), "connected via"); n != 2 {
		t.Fatalf("switching to a direct path was not logged:\n%s", buf.String())
	}
}
