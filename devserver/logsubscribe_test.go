package devserver_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

func TestLogBufferSubscriberReceivesLinesAsAppended(t *testing.T) {
	logs := &devserver.LogBuffer{}
	sub := logs.Subscribe(0, "", "")
	defer sub.Close()

	w := logs.Writer(devserver.StreamStderr, devserver.PhaseDev)
	mustWrite(t, w, "ready on :3000\n")

	page := waitLogPage(t, sub.C, time.Second)
	if len(page.Lines) != 1 || page.Lines[0].Text != "ready on :3000" {
		t.Fatalf("subscriber saw %+v, want one ready line", page)
	}
	if page.Cursor == 0 {
		t.Fatal("cursor never advanced")
	}
}

func TestLogBufferSubscriberRespectsStreamAndPhaseFilter(t *testing.T) {
	logs := &devserver.LogBuffer{}
	mustWrite(t, logs.Writer(devserver.StreamStderr, devserver.PhaseInstall), "npm WARN peer dep\n")
	mustWrite(t, logs.Writer(devserver.StreamStdout, devserver.PhaseDev), "GET / 200\n")

	sub := logs.Subscribe(0, devserver.StreamStderr, devserver.PhaseDev)
	defer sub.Close()

	mustWrite(t, logs.Writer(devserver.StreamStderr, devserver.PhaseDev), "Failed to compile\n")
	page := waitLogPage(t, sub.C, time.Second)
	if len(page.Lines) != 1 || page.Lines[0].Text != "Failed to compile" {
		t.Fatalf("filtered subscriber saw %+v", page)
	}
	if page.Lines[0].Stream != devserver.StreamStderr || page.Lines[0].Phase != devserver.PhaseDev {
		t.Fatalf("tags lost on the wire: %+v", page.Lines[0])
	}
}

func TestLogBufferSubscriberReportsMissedLinesOnOverflow(t *testing.T) {
	devserver.TestSubscribeQueueSize = 2
	defer func() { devserver.TestSubscribeQueueSize = 0 }()

	logs := &devserver.LogBuffer{}
	sub := logs.Subscribe(0, "", "")
	defer sub.Close()

	w := logs.Writer(devserver.StreamStdout, devserver.PhaseDev)
	for i := 0; i < 32; i++ {
		mustWrite(t, w, fmt.Sprintf("line %d\n", i))
	}

	var gotLines int
	var missed int64
	drain := func() {
		for {
			select {
			case page, ok := <-sub.C:
				if !ok {
					return
				}
				missed += page.Missed
				gotLines += len(page.Lines)
			default:
				return
			}
		}
	}
	drain()
	sub.Close()
	drain()
	if gotLines != 32 {
		t.Fatalf("got %d line(s), want 32", gotLines)
	}
	if missed == 0 {
		t.Fatal("expected a missed-lines marker when the subscriber could not keep up")
	}
}

func waitLogPage(t *testing.T, ch <-chan devserver.LogPage, d time.Duration) devserver.LogPage {
	t.Helper()
	select {
	case page, ok := <-ch:
		if !ok {
			t.Fatal("subscription closed before a page arrived")
		}
		return page
	case <-time.After(d):
		t.Fatalf("timed out waiting for a log page after %s", d)
		return devserver.LogPage{}
	}
}
