package conductor_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func TestRemoteErrorWatcherPushesFixToBox(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	pin := "watchr"

	box, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), pin)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(ctx)
	logs := &devserver.LogBuffer{}
	box.Srv.Logs = logs.String
	box.Srv.LogsSelect = func(stream, phase string) string {
		return logs.Select(devserver.Stream(stream), devserver.Phase(phase))
	}
	box.Srv.LogsSince = logs.Since
	box.Srv.LogsSubscribe = logs.Subscribe
	boxURL, err := box.StartServer()
	if err != nil {
		t.Fatal(err)
	}

	replica, err := canonical.OpenRemote(ctx, filepath.Join(t.TempDir(), "replica"), pin, boxURL)
	if err != nil {
		t.Fatal(err)
	}

	logsURL := conductor.LogsURLFromRemote(replica.RemoteURL())
	if logsURL == "" {
		t.Fatalf("could not derive /logs URL from %q", replica.RemoteURL())
	}

	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "ERROR: something exploded in page.tsx")

	c := &triggerClock{t: time.Unix(1700000000, 0)}
	watcher := &conductor.ErrorWatcher{
		Host:    replica,
		Logs:    &conductor.RemoteLogSource{URL: logsURL},
		ID:      sbGit.SessionIdentity("conductor", pin),
		Harness: "claude",
		Now:     c.now,
		Fix: func(ctx context.Context, errLog string, files map[string]string) (string, string, error) {
			if !strings.Contains(errLog, "exploded") {
				t.Errorf("watcher did not receive the box's remote log: %q", errLog)
			}
			return "fix.txt", "patched by the watcher\n", nil
		},
	}
	if err := watcher.Tick(ctx); err != nil {
		t.Fatalf("watcher tick: %v", err)
	}
	c.add(30 * time.Second)
	if err := watcher.Tick(ctx); err != nil {
		t.Fatalf("watcher tick: %v", err)
	}
	if watcher.Fixes != 1 {
		t.Fatalf("expected exactly one fix pushed, got %d", watcher.Fixes)
	}

	if got := readMain(ctx, t, box, "fix.txt"); got != "patched by the watcher\n" {
		t.Fatalf("fix not on box main: %q", got)
	}
}

func TestLogsURLFromRemote(t *testing.T) {
	cases := map[string]string{
		"http://box:37253/canonical.git": "http://box:37253/logs",
		"https://box:8443/canonical.git": "https://box:8443/logs",
		"/var/lib/club/bare.git":         "",
		"file:///tmp/bare.git":           "",
	}
	for in, want := range cases {
		if got := conductor.LogsURLFromRemote(in); got != want {
			t.Errorf("LogsURLFromRemote(%q) = %q, want %q", in, got, want)
		}
	}
}
