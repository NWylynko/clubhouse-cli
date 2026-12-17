package durability_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/durability"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

type statusLog struct {
	mu     sync.Mutex
	events []controlplane.Event
}

func (l *statusLog) record(kind string, p map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, controlplane.Event{Kind: kind, Payload: p})
}

func (l *statusLog) snapshot() []controlplane.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]controlplane.Event(nil), l.events...)
}

func (l *statusLog) kinds() string {
	var out []string
	for _, e := range l.snapshot() {
		out = append(out, e.Kind)
	}
	return strings.Join(out, ",")
}

func hostBareWithMain(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	bare := filepath.Join(root, "bare.git")
	work := filepath.Join(root, "work")
	must(t, sbGit.Run(ctx, "", "init", "--bare", bare))
	must(t, sbGit.Run(ctx, "", "clone", bare, work))
	c := &sbGit.Cmd{Dir: work, Env: sbGit.SessionIdentity("host", "drip01").EnvVars()}
	must(t, os.WriteFile(filepath.Join(work, "f.txt"), []byte("x\n"), 0o644))
	must(t, c.Run(ctx, "add", "f.txt"))
	must(t, c.Run(ctx, "commit", "-m", "c"))
	must(t, c.Run(ctx, "branch", "-M", "main"))
	must(t, c.Run(ctx, "push", "origin", "main"))
	return bare
}

func dripHome(t *testing.T) {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	sbGit.ResetResolveForTest()
	gittest.RequireBin(t)
}

func waitUntil(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAFailedMirrorPushIsRetriedUntilItLandsWithoutAnotherTrigger(t *testing.T) {
	dripHome(t)
	const token = "ghp_drip-retry"
	remote := gittest.StartHTTPSRemote(t, token)
	bare := hostBareWithMain(t)
	remote.FailNext(3)

	var st statusLog
	m := &durability.Mirror{
		Bare: bare, Config: durability.Config{RemoteURL: remote.URL, Token: token},
		RetryMin: 30 * time.Millisecond, RetryMax: 120 * time.Millisecond,
		OnStatus: st.record,
	}
	t.Cleanup(m.Close)
	m.Trigger(context.Background())

	waitUntil(t, 20*time.Second, "the mirror to land main after the outage", func() bool {
		p, _, _ := m.Stats()
		return p > 0
	})
	want, _ := sbGit.Output(context.Background(), bare, "rev-parse", "main")
	got, _ := sbGit.Output(context.Background(), remote.Bare, "rev-parse", "main")
	if strings.TrimSpace(got) != strings.TrimSpace(want) {
		t.Fatalf("mirror main = %q, want %q", got, want)
	}
	waitUntil(t, 5*time.Second, "mirror.recovered", func() bool { return strings.HasSuffix(st.kinds(), controlplane.EventMirrorRecovered) })
	if k := st.kinds(); k != "mirror.failed,mirror.recovered" {
		t.Fatalf("events = %s, want one mirror.failed (not one per retry) then mirror.recovered", k)
	}
	ev := st.snapshot()
	if ev[0].Payload["reason"] != string(controlplane.MirrorNetwork) {
		t.Fatalf("an outage was reported as %v, want network", ev[0].Payload["reason"])
	}
	if n, _ := ev[1].Payload["attempts"].(int); n < 2 {
		t.Fatalf("mirror.recovered counts %v failed attempts, want the retries", ev[1].Payload["attempts"])
	}
}

func TestAHostWithNoTokenPausesTheMirrorAndSaysNoToken(t *testing.T) {
	dripHome(t)
	remote := gittest.StartHTTPSRemote(t, "ghp_someone-elses")
	bare := hostBareWithMain(t)

	var st statusLog
	m := &durability.Mirror{
		Bare: bare, Config: durability.Config{RemoteURL: remote.URL},
		RetryMin: 10 * time.Millisecond, RetryMax: 20 * time.Millisecond,
		OnStatus: st.record,
	}
	t.Cleanup(m.Close)
	m.Trigger(context.Background())
	waitUntil(t, 5*time.Second, "mirror.failed", func() bool { return st.kinds() != "" })
	time.Sleep(300 * time.Millisecond)
	m.Trigger(context.Background())
	time.Sleep(300 * time.Millisecond)

	ev := st.snapshot()
	if len(ev) != 1 || ev[0].Kind != controlplane.EventMirrorFailed || ev[0].Payload["reason"] != string(controlplane.MirrorNoToken) {
		t.Fatalf("events = %+v, want exactly one mirror.failed {reason: no_token}", ev)
	}
	if remote.Refused() != 0 || remote.AuthedPushes() != 0 {
		t.Fatalf("a host with no token still tried the remote (%d refused, %d pushes)", remote.Refused(), remote.AuthedPushes())
	}
	if _, _, err := m.Stats(); err == nil {
		t.Fatal("Stats reports no error for a mirror paused on no_token")
	}
}

func TestAWrongTokenIsAuthFailedAndNeverReachesTheEventOrTheLog(t *testing.T) {
	dripHome(t)
	remote := gittest.StartHTTPSRemote(t, "ghp_the-right-one")
	bare := hostBareWithMain(t)
	const wrong = "ghp_wrong0123456789abcdefABCDEF012345"
	logPath := filepath.Join(t.TempDir(), "mirror.log")
	withUserinfo := strings.Replace(remote.URL, "https://", "https://nick:"+wrong+"@", 1)

	var st statusLog
	m := &durability.Mirror{
		Bare: bare, Config: durability.Config{RemoteURL: withUserinfo, Token: wrong},
		RetryMin: time.Hour, LogPath: logPath, OnStatus: st.record,
	}
	t.Cleanup(m.Close)
	m.Trigger(context.Background())
	waitUntil(t, 20*time.Second, "mirror.failed", func() bool { return st.kinds() != "" })

	ev := st.snapshot()
	if ev[0].Payload["reason"] != string(controlplane.MirrorAuthFailed) {
		t.Fatalf("a refused token was reported as %v, want auth_failed", ev[0].Payload["reason"])
	}
	host := strings.SplitN(strings.TrimPrefix(remote.URL, "https://"), "/", 2)[0]
	for _, e := range ev {
		b, _ := json.Marshal(e.Payload)
		for _, leak := range []string{wrong, "nick", host, "https://", "org/repo", "x-access-token"} {
			if strings.Contains(string(b), leak) {
				t.Fatalf("the mirror event %s carries %q", b, leak)
			}
		}
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("the raw error was not kept in the host's local mirror log: %v", err)
	}
	if strings.Contains(string(raw), wrong) {
		t.Fatalf("the local mirror log carries the token: %q", raw)
	}
	if !strings.Contains(string(raw), "auth_failed") {
		t.Fatalf("the local mirror log does not name the reason: %q", raw)
	}
}
