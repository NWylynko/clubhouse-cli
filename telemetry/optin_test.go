package telemetry_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/telemetry"
)

func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CLUB_HOME", dir)
	unset(t, telemetry.EnvMode)
	return dir
}

func unset(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "placeholder-for-cleanup")
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
}

func TestAMachineThatHasNeverBeenConfiguredIsOff(t *testing.T) {
	home(t)
	on, why := telemetry.Resolve()
	if on {
		t.Fatalf("a fresh machine reports telemetry ON (%s)", why)
	}
	if !strings.Contains(why, "off") {
		t.Fatalf("the reason does not say it is off: %q", why)
	}
	if !strings.Contains(why, "default") {
		t.Fatalf("the reason does not say it is the default: %q", why)
	}
}

func TestOnAndOffRoundTripThroughDefaults(t *testing.T) {
	dir := home(t)

	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	if on, why := telemetry.Resolve(); !on {
		t.Fatalf("after `on`, resolve = off (%s)", why)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "defaults.json"))
	if err != nil {
		t.Fatalf("defaults.json not written: %v", err)
	}
	if !strings.Contains(string(raw), "telemetry") {
		t.Fatalf("the setting is not in defaults.json:\n%s", raw)
	}

	if err := telemetry.SetMode(false); err != nil {
		t.Fatal(err)
	}
	if on, why := telemetry.Resolve(); on {
		t.Fatalf("after `off`, resolve = on (%s)", why)
	}
	raw, _ = os.ReadFile(filepath.Join(dir, "defaults.json"))
	if !strings.Contains(string(raw), `"telemetry"`) {
		t.Fatalf("`off` did not record a decision:\n%s", raw)
	}
	if on, _ := telemetry.Resolve(); on {
		t.Fatal("a re-read after off says on")
	}
}

func TestTheSettingDoesNotClobberTheWizardsPreFills(t *testing.T) {
	dir := home(t)
	path := filepath.Join(dir, "defaults.json")
	if err := os.WriteFile(path, []byte(`{"brief":"a chess app","boxTarget":"nick@remote-box","usedBox":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("defaults.json is no longer valid json: %v\n%s", err, raw)
	}
	if got["brief"] != "a chess app" || got["boxTarget"] != "nick@remote-box" || got["usedBox"] != true {
		t.Fatalf("the wizard's pre-fills were clobbered: %v", got)
	}
	if got["telemetry"] != "on" {
		t.Fatalf("telemetry = %v, want on", got["telemetry"])
	}
}

func TestAManagedBoxRecordsWithoutBeingConfigured(t *testing.T) {
	home(t)
	t.Setenv(telemetry.EnvMode, "on")
	on, why := telemetry.Resolve()
	if !on {
		t.Fatalf("a managed box reports off (%s)", why)
	}
	if !strings.Contains(why, "box") && !strings.Contains(why, telemetry.EnvMode) {
		t.Fatalf("the reason does not explain where the setting came from: %q", why)
	}

	t.Setenv(telemetry.EnvMode, "off")
	if on, _ := telemetry.Resolve(); on {
		t.Fatal("a box told off reports on")
	}

	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	if on, why := telemetry.Resolve(); on {
		t.Fatalf("a box told off was overridden by a file (%s)", why)
	}
}

func TestAMachineWithTelemetryOffMakesZeroRequests(t *testing.T) {
	home(t)
	var hits atomic.Int64
	ing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(202)
	}))
	defer ing.Close()

	em := telemetry.ForMember(telemetry.MemberConfig{
		PIN: "opt001", Advertised: ing.URL, Ticket: "v1.a.b",
	})
	defer em.Close()
	if em.Enabled() {
		t.Fatal("an unconfigured machine built an enabled emitter")
	}
	for i := 0; i < 500; i++ {
		em.Emit("client.log", telemetry.Event{Body: "merger tick"})
	}
	time.Sleep(300 * time.Millisecond)
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d telemetry request(s) from a machine that never opted in", n)
	}
	if em.Dropped() != 0 {
		t.Fatalf("a disabled emitter queued %d envelope(s)", em.Dropped())
	}

	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	live := telemetry.ForMember(telemetry.MemberConfig{
		PIN: "opt001", Advertised: ing.URL, Ticket: "v1.a.b",
	})
	defer live.Close()
	if !live.Enabled() {
		t.Fatal("an opted-in machine built a disabled emitter")
	}
	live.Emit("client.log", telemetry.Event{Body: "merger tick"})
	deadline := time.Now().Add(5 * time.Second)
	for hits.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("an opted-in machine sent nothing")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOptedInWithNoAdvertisedIngestSendsNothing(t *testing.T) {
	home(t)
	if err := telemetry.SetMode(true); err != nil {
		t.Fatal(err)
	}
	em := telemetry.ForMember(telemetry.MemberConfig{PIN: "opt002", Advertised: "", Ticket: "v1.a.b"})
	defer em.Close()
	if em.Enabled() {
		t.Fatal("an emitter with nowhere to post reports enabled")
	}
}
