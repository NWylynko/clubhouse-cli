package console_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/console"
	"github.com/nwylynko/clubhouse-cli/logx"
)

func TestConsoleIsRefusedWithoutATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()

	if console.Interactive(false, w, r) {
		t.Fatal("a pipe was treated as a terminal — piped output would be full of escape codes")
	}
	if console.Interactive(true, os.Stdout, os.Stdin) {
		t.Fatal("--no-console did not opt out")
	}
}

func TestLogxIsDivertedWhileTheConsoleIsUpAndRestoredAfter(t *testing.T) {
	var stderr bytes.Buffer
	logx.SetOutput(&stderr)
	defer logx.SetOutput(os.Stderr)

	var captured []string
	restore := console.DivertTo(func(component, text string) {
		captured = append(captured, component+": "+text)
	})

	logx.New("merger").Infof("merged client/ada into main")
	if stderr.Len() != 0 {
		t.Fatalf("a log line reached the terminal while the console owned it: %q", stderr.String())
	}
	if len(captured) != 1 || !strings.Contains(captured[0], "merger: merged client/ada into main") {
		t.Fatalf("the diverted line lost its component or its text: %+v", captured)
	}

	restore()
	logx.New("host").Infof("back on stderr")
	if !strings.Contains(stderr.String(), "back on stderr") {
		t.Fatalf("logx never came back after the console closed: %q", stderr.String())
	}
}
