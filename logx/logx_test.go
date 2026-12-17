package logx_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/logx"
)

func TestLevelGatingAndFormat(t *testing.T) {
	var buf bytes.Buffer
	logx.SetOutput(&buf)
	defer logx.SetOutput(os.Stderr)

	prev := logx.SetLevel(logx.LevelInfo)
	defer logx.SetLevel(prev)

	log := logx.New("host")
	log.Debugf("tick %d", 3)
	log.Infof("merged %s into main", "client/alice")
	log.Errorf("push failed: %v", "boom")

	got := buf.String()
	if strings.Contains(got, "tick 3") {
		t.Fatalf("debug line leaked at info level:\n%s", got)
	}
	for _, want := range []string{"INFO", "host", "merged client/alice into main", "ERROR", "push failed: boom"} {
		if !strings.Contains(got, want) {
			t.Fatalf("log output missing %q:\n%s", want, got)
		}
	}
}

func TestDebugEnabledFlips(t *testing.T) {
	prev := logx.SetLevel(logx.LevelDebug)
	defer logx.SetLevel(prev)
	if !logx.DebugEnabled() {
		t.Fatal("logx.DebugEnabled should be true at debug level")
	}
	logx.SetLevel(logx.LevelInfo)
	if logx.DebugEnabled() {
		t.Fatal("logx.DebugEnabled should be false at info level")
	}
}

func TestDebugVisibleWhenEnabled(t *testing.T) {
	var buf bytes.Buffer
	logx.SetOutput(&buf)
	defer logx.SetOutput(os.Stderr)
	prev := logx.SetLevel(logx.LevelDebug)
	defer logx.SetLevel(prev)

	logx.New("git").Debugf("clone %s (%s)", "origin", "1.2s")
	if !strings.Contains(buf.String(), "clone origin") || !strings.Contains(buf.String(), "DEBUG") {
		t.Fatalf("debug line not emitted at debug level:\n%s", buf.String())
	}
}
