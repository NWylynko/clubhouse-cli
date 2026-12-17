package devserver_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

func TestLogBufferSeparatesWatchableStderrFromEverythingElse(t *testing.T) {
	logs := &devserver.LogBuffer{}

	if err := devserver.Install(context.Background(), t.TempDir(),
		[]string{"sh", "-c", "echo 'npm WARN ERESOLVE overriding peer dependency' >&2; echo 'added 367 packages'"},
		logs.Writer(devserver.StreamStderr, devserver.PhaseInstall)); err != nil {
		t.Fatal(err)
	}

	s := &devserver.Supervisor{
		WorkDir: t.TempDir(),
		Logs:    logs,
		Command: []string{"sh", "-c", "echo 'GET / 200 in 80ms'; echo 'Blocked cross-origin request' >&2"},
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("dev command never finished")
	}

	logs.WriteLine(devserver.StreamClub, devserver.PhaseDev,
		"club: dev server exited immediately 3 times in a row. Its last output:\n"+logs.Tail(20))

	all := logs.String()
	for _, want := range []string{
		"npm WARN ERESOLVE", "added 367 packages",
		"GET / 200 in 80ms", "Blocked cross-origin request",
		"exited immediately 3 times",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("merged view lost %q:\n%s", want, all)
		}
	}

	watched := logs.Select(devserver.StreamStderr, devserver.PhaseDev)
	if !strings.Contains(watched, "Blocked cross-origin request") {
		t.Fatalf("dev stderr must reach the watcher, got:\n%s", watched)
	}
	if strings.Contains(watched, "npm WARN ERESOLVE") {
		t.Fatalf("install-phase stderr must not reach the watcher, got:\n%s", watched)
	}
	if strings.Contains(watched, "GET / 200") {
		t.Fatalf("dev stdout must not reach the watcher, got:\n%s", watched)
	}
	if strings.Contains(watched, "exited immediately") {
		t.Fatalf("club's own narration must never reach the watcher — that is the feedback loop, got:\n%s", watched)
	}
}

func TestLogBufferReassemblesPartialWritesBeforeTagging(t *testing.T) {
	logs := &devserver.LogBuffer{}
	w := logs.Writer(devserver.StreamStderr, devserver.PhaseDev)
	for _, chunk := range []string{"Failed to ", "compile\n", "Module not ", "found: 'x'\n"} {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	watched := logs.Select(devserver.StreamStderr, devserver.PhaseDev)
	for _, want := range []string{"Failed to compile", "Module not found: 'x'"} {
		if !strings.Contains(watched, want) {
			t.Fatalf("reassembly lost %q, got:\n%s", want, watched)
		}
	}
}

func TestLogBufferFlushesUnterminatedFinalLine(t *testing.T) {
	logs := &devserver.LogBuffer{}
	w := logs.Writer(devserver.StreamStderr, devserver.PhaseDev)
	if _, err := w.Write([]byte("panic: nil map write")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "panic: nil map write") {
		t.Fatalf("unterminated line lost from merged view: %q", logs.String())
	}
	if !strings.Contains(logs.Select(devserver.StreamStderr, devserver.PhaseDev), "panic: nil map write") {
		t.Fatal("unterminated line lost from the watcher view")
	}
}
