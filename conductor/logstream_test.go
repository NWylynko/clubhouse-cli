package conductor_test

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/gitserver"
)

type countingTransport struct{ n atomic.Int64 }

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return http.DefaultTransport.RoundTrip(r)
}

func countingClient() (*http.Client, func() int64) {
	ct := &countingTransport{}
	return &http.Client{Transport: ct}, ct.n.Load
}

func logHost(t *testing.T) (*devserver.LogBuffer, string) {
	t.Helper()
	logs := &devserver.LogBuffer{}
	srv := &gitserver.Server{
		Bare: t.TempDir(),
		Logs: logs.String,
		LogsSelect: func(stream, phase string) string {
			return logs.Select(devserver.Stream(stream), devserver.Phase(phase))
		},
		LogsSince:     logs.Since,
		LogsSubscribe: logs.Subscribe,
	}
	url, err := srv.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	return logs, strings.TrimSuffix(url, "/canonical.git") + "/logs"
}

func TestRemoteLogSourceHoldsAStreamInsteadOfPollingEveryTick(t *testing.T) {
	logs, url := logHost(t)
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "ERROR: first")

	client, requests := countingClient()
	src := &conductor.RemoteLogSource{URL: url, Client: client}
	defer src.Close()

	if got := src.Watchable(); !strings.Contains(got, "ERROR: first") {
		t.Fatalf("first read missed the existing buffer: %q", got)
	}
	after := requests()

	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "ERROR: second")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(src.Watchable(), "ERROR: second") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(src.Watchable(), "ERROR: second") {
		t.Fatal("a line appended after the first read never arrived — the stream is not being followed")
	}

	for i := 0; i < 10; i++ {
		src.Watchable()
	}
	if n := requests() - after; n > 1 {
		t.Fatalf("%d extra HTTP requests for 10 Watchable() reads — this is still a poll", n)
	}
}

func TestRemoteLogSourceExcludesInstallNoiseAndClubsOwnNarration(t *testing.T) {
	logs, url := logHost(t)
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseInstall, "npm ERESOLVE could not resolve")
	logs.WriteLine(devserver.StreamClub, devserver.PhaseDev, "club says: ERROR: something exploded")
	logs.WriteLine(devserver.StreamStdout, devserver.PhaseDev, "ready on :3000")
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "ERROR: the real one")

	src := &conductor.RemoteLogSource{URL: url}
	defer src.Close()

	got := src.Watchable()
	if !strings.Contains(got, "ERROR: the real one") {
		t.Fatalf("watchable view lost the dev-server stderr line: %q", got)
	}
	for _, banned := range []string{"ERESOLVE", "club says", "ready on :3000"} {
		if strings.Contains(got, banned) {
			t.Fatalf("watchable view leaked %q — the watcher would trigger on it: %q", banned, got)
		}
	}
}

func TestRemoteLogSourceReconnectsThroughTheResolver(t *testing.T) {
	oldLogs, oldURL := logHost(t)
	oldLogs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "ERROR: on the old holder")
	newLogs, newURL := logHost(t)
	newLogs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "ERROR: on the new holder")

	current := oldURL
	src := &conductor.RemoteLogSource{
		URL:     oldURL,
		Resolve: func(context.Context) (string, error) { return current, nil },
		Floor:   50 * time.Millisecond,
	}
	defer src.Close()

	if got := src.Watchable(); !strings.Contains(got, "on the old holder") {
		t.Fatalf("did not read the original holder: %q", got)
	}

	current = newURL
	src.Reconnect()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(src.Watchable(), "on the new holder") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("never followed the dev lease to its new holder; view = %q", src.Watchable())
}
