package hoststart_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/hoststart"
)

func TestADevCommandThatFinishesCleanlyIsNotRestartedUntilClubGivesUp(t *testing.T) {
	work := t.TempDir()
	runs := filepath.Join(work, "runs")
	logs := &devserver.LogBuffer{}
	sup := &devserver.Supervisor{
		WorkDir: work,
		Command: []string{"sh", "-c", "echo exported >> runs; echo export done"},
		Logs:    logs,
	}
	ctx := context.Background()
	if err := sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	r := &hoststart.Running{Dev: sup}
	for i := 0; i < 8; i++ {
		select {
		case <-sup.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the dev command never finished")
		}
		r.KeepDevAlive(ctx, false)
	}
	t.Cleanup(func() { _ = sup.Stop() })

	b, _ := os.ReadFile(runs)
	if n := strings.Count(string(b), "exported"); n > 2 {
		t.Errorf("a dev command that exits 0 straight away ran %d times; club should stop after it finishes on its own twice", n)
	}
	all := logs.String()
	for _, want := range []string{"finishes on its own", "leave dev unset if it has no server"} {
		if !strings.Contains(all, want) {
			t.Errorf("the dev log does not say %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "exited immediately") {
		t.Errorf("a clean exit was reported as a crash loop:\n%s", all)
	}
}

func TestADevCommandThatCrashesStraightAwayIsStillRetriedAndThenGivenUpOn(t *testing.T) {
	work := t.TempDir()
	logs := &devserver.LogBuffer{}
	sup := &devserver.Supervisor{WorkDir: work, Command: []string{"sh", "-c", "echo boom >&2; exit 1"}, Logs: logs}
	ctx := context.Background()
	if err := sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	r := &hoststart.Running{Dev: sup}
	for i := 0; i < 8; i++ {
		select {
		case <-sup.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the dev command never finished")
		}
		r.KeepDevAlive(ctx, false)
	}
	t.Cleanup(func() { _ = sup.Stop() })
	all := logs.String()
	if !strings.Contains(all, "exited immediately 4 times in a row") {
		t.Errorf("a crashing dev command should still be retried and then given up on:\n%s", all)
	}
	if strings.Contains(all, "finishes on its own") {
		t.Errorf("a crash was reported as a command that finishes on its own:\n%s", all)
	}
}
