package devserver_test

import (
	"testing"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

func TestLogCursorFollowsWithoutRepeatingLines(t *testing.T) {
	logs := &devserver.LogBuffer{}
	w := logs.Writer(devserver.StreamStderr, devserver.PhaseDev)
	mustWrite(t, w, "ready on :3000\n")

	first, cursor := logs.Since(0, "", "")
	if len(first) != 1 || first[0].Text != "ready on :3000" {
		t.Fatalf("first read = %+v", first)
	}
	if first[0].Stream != devserver.StreamStderr || first[0].Phase != devserver.PhaseDev {
		t.Fatalf("line lost its tags: %+v", first[0])
	}
	if cursor == 0 {
		t.Fatal("cursor never advanced — a follower would re-read from the start forever")
	}

	if again, c2 := logs.Since(cursor, "", ""); len(again) != 0 || c2 != cursor {
		t.Fatalf("re-reading at the cursor returned %d line(s), want 0", len(again))
	}

	mustWrite(t, w, "compiled in 40ms\n")
	next, cursor2 := logs.Since(cursor, "", "")
	if len(next) != 1 || next[0].Text != "compiled in 40ms" {
		t.Fatalf("follow read = %+v", next)
	}
	if cursor2 <= cursor {
		t.Fatalf("cursor went backwards: %d → %d", cursor, cursor2)
	}
}

func TestLogCursorFiltersByStreamAndPhase(t *testing.T) {
	logs := &devserver.LogBuffer{}
	mustWrite(t, logs.Writer(devserver.StreamStderr, devserver.PhaseInstall), "npm WARN peer dep\n")
	mustWrite(t, logs.Writer(devserver.StreamStdout, devserver.PhaseDev), "GET / 200\n")
	mustWrite(t, logs.Writer(devserver.StreamStderr, devserver.PhaseDev), "Failed to compile\n")

	lines, _ := logs.Since(0, devserver.StreamStderr, devserver.PhaseDev)
	if len(lines) != 1 || lines[0].Text != "Failed to compile" {
		t.Fatalf("filtered read = %+v", lines)
	}
	all, _ := logs.Since(0, "", "")
	if len(all) != 3 {
		t.Fatalf("unfiltered read = %d line(s), want 3", len(all))
	}
}

func TestLogCursorRepeatsAnUnterminatedLineUntilItCompletes(t *testing.T) {
	logs := &devserver.LogBuffer{}
	w := logs.Writer(devserver.StreamStderr, devserver.PhaseDev)
	mustWrite(t, w, "done\npanic: nil map")

	lines, cursor := logs.Since(0, "", "")
	if len(lines) != 2 || lines[1].Text != "panic: nil map" {
		t.Fatalf("open line not shown: %+v", lines)
	}
	mustWrite(t, w, " write\n")
	again, _ := logs.Since(cursor, "", "")
	if len(again) != 1 || again[1-1].Text != "panic: nil map write" {
		t.Fatalf("completed line not re-sent whole: %+v", again)
	}
	if again[0].Seq != lines[1].Seq {
		t.Fatalf("the completed line changed seq (%d → %d) — a follower would show it twice",
			lines[1].Seq, again[0].Seq)
	}
}

func TestLogCursorSurvivesAReset(t *testing.T) {
	logs := &devserver.LogBuffer{}
	w := logs.Writer(devserver.StreamStderr, devserver.PhaseDev)
	mustWrite(t, w, "old line\n")
	_, cursor := logs.Since(0, "", "")

	logs.Reset()
	mustWrite(t, logs.Writer(devserver.StreamStderr, devserver.PhaseDev), "new line\n")

	lines, _ := logs.Since(cursor, "", "")
	if len(lines) != 1 || lines[0].Text != "new line" {
		t.Fatalf("after a reset the follower saw %+v — a stale cursor must not replay or skip", lines)
	}
}

func mustWrite(t *testing.T, w interface{ Write([]byte) (int, error) }, s string) {
	t.Helper()
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
}
