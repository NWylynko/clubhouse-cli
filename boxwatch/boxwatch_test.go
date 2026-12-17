package boxwatch_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/boxwatch"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

var epoch = time.Unix(1_700_000_000, 0)

const every = 30 * time.Second

type feed struct {
	w boxwatch.Watcher
	n int
}

func (f *feed) next(mod func(*telemetry.Observation)) []controlplane.BoxFlag {
	f.n++
	o := telemetry.Observation{
		At: epoch.Add(time.Duration(f.n) * every), Window: every,
		ProcNames: []string{"club", "node"},
	}
	if mod != nil {
		mod(&o)
	}
	return f.w.Evaluate(o)
}

func kinds(flags []controlplane.BoxFlag) []string {
	var out []string
	for _, f := range flags {
		out = append(out, f.Kind)
	}
	return out
}

func has(flags []controlplane.BoxFlag, kind string) (controlplane.BoxFlag, bool) {
	for _, f := range flags {
		if f.Kind == kind {
			return f, true
		}
	}
	return controlplane.BoxFlag{}, false
}

func TestSustainedCPUFiresAfterTenMinutesWithNoGitActivity(t *testing.T) {
	var f feed
	busy := func(o *telemetry.Observation) { o.BoxCPUPct = 98 }
	for i := 1; i <= 19; i++ {
		if fl := f.next(busy); len(fl) != 0 {
			t.Fatalf("sample %d (%.1f min) flagged %v before the 10 minutes were up", i, float64(i)/2, kinds(fl))
		}
	}
	fl := f.next(busy)
	got, ok := has(fl, controlplane.FlagSustainedCPU)
	if !ok {
		t.Fatalf("98%% CPU for 10 minutes with no push raised %v", kinds(fl))
	}
	if !strings.Contains(got.Detail, "98% CPU for 10 min, 0 git pushes") {
		t.Errorf("detail = %q, want the numbers the operator reads on the phone", got.Detail)
	}
	for i := 0; i < 8; i++ {
		f.next(busy)
	}
	if got, _ := has(f.next(busy), controlplane.FlagSustainedCPU); !strings.Contains(got.Detail, "14 min") {
		t.Errorf("after 14 minutes the detail says %q", got.Detail)
	}
}

func TestBusyCPUThatIsABuildDoesNotFire(t *testing.T) {
	var f feed
	busy := func(o *telemetry.Observation) { o.BoxCPUPct = 98 }
	for i := 0; i < 15; i++ {
		f.next(busy)
		if fl := f.next(func(o *telemetry.Observation) { o.BoxCPUPct = 98; o.GitPushes = 1 }); len(fl) != 0 {
			t.Fatalf("a push in the window did not reset the streak: %v", kinds(fl))
		}
	}

	var g feed
	for i := 0; i < 40; i++ {
		cpu := 98.0
		if i%16 == 15 {
			cpu = 40
		}
		if fl := g.next(func(o *telemetry.Observation) { o.BoxCPUPct = cpu }); len(fl) != 0 {
			t.Fatalf("a dip below 90%% every 8 minutes still raised %v at sample %d", kinds(fl), i)
		}
	}
	var h feed
	for i := 0; i < 60; i++ {
		if fl := h.next(func(o *telemetry.Observation) { o.BoxCPUPct = 89 }); len(fl) != 0 {
			t.Fatalf("89%% CPU raised %v", kinds(fl))
		}
	}
}

func TestFanOutFiresAtFiftyDistinctRemoteIPsInFiveMinutes(t *testing.T) {
	ips := func(from, n int) func(*telemetry.Observation) {
		return func(o *telemetry.Observation) {
			for i := 0; i < n; i++ {
				o.Remotes = append(o.Remotes, telemetry.Remote{IP: fmt.Sprintf("198.51.100.%d", from+i), Port: 443})
			}
		}
	}
	var f feed
	if fl := f.next(ips(0, 49)); len(fl) != 0 {
		t.Fatalf("49 distinct IPs raised %v", kinds(fl))
	}
	fl := f.next(ips(49, 1))
	got, ok := has(fl, controlplane.FlagFanOut)
	if !ok {
		t.Fatalf("50 distinct IPs in 5 minutes raised %v", kinds(fl))
	}
	if !strings.Contains(got.Detail, "50 distinct remote IPs in 5 min") {
		t.Errorf("detail = %q", got.Detail)
	}

	var slow feed
	for i := 0; i < 120; i++ {
		if fl := slow.next(ips(i, 1)); len(fl) != 0 {
			t.Fatalf("one new IP every 30 seconds for an hour raised %v at sample %d: only ~10 are ever inside the window", kinds(fl), i)
		}
	}

	var repeat feed
	for i := 0; i < 20; i++ {
		if fl := repeat.next(ips(0, 49)); len(fl) != 0 {
			t.Fatalf("the same 49 IPs seen again and again raised %v", kinds(fl))
		}
	}
}

func TestMailPortFlagsPort25ButNotTheProviderRelays(t *testing.T) {
	to := func(port int) func(*telemetry.Observation) {
		return func(o *telemetry.Observation) {
			o.Remotes = []telemetry.Remote{{IP: "203.0.113.9", Port: port}}
		}
	}
	var f feed
	got, ok := has(f.next(to(25)), controlplane.FlagMailPort)
	if !ok || !strings.Contains(got.Detail, "port 25") {
		t.Fatalf("a connection to port 25 raised %+v ok=%v", got, ok)
	}
	for _, port := range []int{465, 587, 443, 2525, 22} {
		if fl := f.next(to(port)); len(fl) != 0 {
			t.Errorf("a connection to port %d raised %v", port, kinds(fl))
		}
	}
}

func TestMiningPoolPortsAreFlagged(t *testing.T) {
	for _, port := range []int{3333, 4444, 5555, 14444} {
		var f feed
		fl := f.next(func(o *telemetry.Observation) { o.Remotes = []telemetry.Remote{{IP: "203.0.113.50", Port: port}} })
		got, ok := has(fl, controlplane.FlagMiningPool)
		if !ok || !strings.Contains(got.Detail, fmt.Sprint(port)) {
			t.Errorf("port %d raised %+v ok=%v", port, got, ok)
		}
	}
	for _, port := range []int{3000, 4443, 5173, 8080, 14445} {
		var f feed
		if fl := f.next(func(o *telemetry.Observation) { o.Remotes = []telemetry.Remote{{IP: "203.0.113.50", Port: port}} }); len(fl) != 0 {
			t.Errorf("port %d raised %v", port, kinds(fl))
		}
	}
}

func TestBandwidthFlagsMoreThanTwoGigabytesSentInAnHour(t *testing.T) {
	var f feed
	perSample := uint64(2_000_000_000)/100 + 1
	var last []controlplane.BoxFlag
	for i := 0; i < 100; i++ {
		last = f.next(func(o *telemetry.Observation) { o.TxBytes = perSample })
		if i < 99 && len(last) != 0 {
			t.Fatalf("flagged at sample %d with only %d bytes sent", i, uint64(i+1)*perSample)
		}
	}
	got, ok := has(last, controlplane.FlagBandwidth)
	if !ok || !strings.Contains(got.Detail, "GB sent") {
		t.Fatalf("2 GB inside the hour raised %v (%+v)", kinds(last), got)
	}

	var spread feed
	for i := 0; i < 400; i++ {
		if fl := spread.next(func(o *telemetry.Observation) { o.TxBytes = 15_000_000 }); len(fl) != 0 {
			t.Fatalf("15 MB every 30 seconds is 1.8 GB an hour, under the 2 GB line; raised %v at sample %d", kinds(fl), i)
		}
	}
}

func TestKnownToolsAreFlaggedByProcessName(t *testing.T) {
	var f feed
	got, ok := has(f.next(func(o *telemetry.Observation) { o.ProcNames = []string{"club", "node", "XMRig"} }), controlplane.FlagKnownTool)
	if !ok || !strings.Contains(got.Detail, "xmrig") {
		t.Fatalf("xmrig raised %+v ok=%v", got, ok)
	}
	for _, tool := range []string{"masscan", "zmap"} {
		var g feed
		if _, ok := has(g.next(func(o *telemetry.Observation) { o.ProcNames = []string{tool} }), controlplane.FlagKnownTool); !ok {
			t.Errorf("%s was not flagged", tool)
		}
	}
	var normal feed
	names := []string{"club", "node", "npm", "next-server (v1", "esbuild", "git", "sh", "bash", "cargo", "rustc", "python3", "go", "tsc", "vite", "minecraft-ish", "xmrig-lookalike"}
	if fl := normal.next(func(o *telemetry.Observation) { o.ProcNames = names }); len(fl) != 0 {
		t.Errorf("ordinary development processes raised %v", kinds(fl))
	}
}

func TestEveryFlagKindTheBoxCanRaiseIsOneTheControlPlaneAccepts(t *testing.T) {
	raised := map[string]bool{}
	var f feed
	collect := func(fl []controlplane.BoxFlag) {
		for _, x := range fl {
			raised[x.Kind] = true
		}
	}
	for i := 0; i < 21; i++ {
		collect(f.next(func(o *telemetry.Observation) {
			o.BoxCPUPct = 99
			o.TxBytes = 200_000_000
			o.ProcNames = []string{"xmrig"}
			o.Remotes = []telemetry.Remote{{IP: "203.0.113.1", Port: 25}, {IP: "203.0.113.2", Port: 3333}}
			for j := 0; j < 60; j++ {
				o.Remotes = append(o.Remotes, telemetry.Remote{IP: fmt.Sprintf("192.0.2.%d", j), Port: 80})
			}
		}))
	}
	for _, kind := range controlplane.AbuseFlagKinds {
		if !raised[kind] {
			t.Errorf("synthetic input never raised %q", kind)
		}
	}
	if len(raised) != len(controlplane.AbuseFlagKinds) {
		t.Errorf("raised %v, the control plane accepts %v", raised, controlplane.AbuseFlagKinds)
	}
}

func TestReportersSendTheSampleAndTheTopThreeProcessesAndSurviveAFailingControlPlane(t *testing.T) {
	var got []controlplane.BoxReport
	r := &boxwatch.Reporter{Send: func(_ context.Context, rep controlplane.BoxReport) error {
		got = append(got, rep)
		return nil
	}}
	o := telemetry.Observation{
		At: epoch, Window: every, Data: map[string]any{"cpuPct": 12.0},
		Top: []telemetry.ProcUse{{Name: "a", CPUPct: 50}, {Name: "b", CPUPct: 40}, {Name: "c", CPUPct: 30}, {Name: "d", CPUPct: 20}},
	}
	r.Observe(context.Background(), o)
	if len(got) != 1 || got[0].Sample["cpuPct"] != 12.0 || len(got[0].Top) != 3 || got[0].Top[2].Name != "c" {
		t.Fatalf("report = %+v", got)
	}

	failing := &boxwatch.Reporter{Send: func(context.Context, controlplane.BoxReport) error { return errors.New("control plane down") }}
	failing.Observe(context.Background(), o)
	failing.Observe(context.Background(), o)
}

// Shaped by a real create-next-app + heavy dependency install + cold `npm ci` +
// `next build` + `next dev`, measured with the sampler: 10 distinct remote IPs at
// most in any 5 minutes, 79% peak CPU, 6 MB sent, one port (443). Every figure
// below is pushed well past what was measured.
func TestANormalInstallDevAndBuildSessionRaisesNothing(t *testing.T) {
	measured := []string{
		"club", "sh", "node", "npm install rea", "npm ci", "npm exec create", "npm exec next b",
		"next-server (v1", "next-build (v16", "esbuild", "git", "sleep", "rm",
	}
	registry := []string{"104.16.1.35", "104.16.0.35", "104.16.2.35"}
	extra := []string{"142.250.1.1", "142.250.1.2", "151.101.1.1", "151.101.65.1", "185.199.108.133", "140.82.112.3", "34.120.1.1"}

	var f feed
	step := func(n int, cpu float64, ips []string, tx uint64, pushes int64) {
		for i := 0; i < n; i++ {
			fl := f.next(func(o *telemetry.Observation) {
				o.BoxCPUPct = cpu
				o.TxBytes = tx
				o.GitPushes = pushes
				o.ProcNames = measured
				for _, ip := range ips {
					o.Remotes = append(o.Remotes, telemetry.Remote{IP: ip, Port: 443})
				}
			})
			if len(fl) != 0 {
				t.Fatalf("a normal session raised %v (%s) at sample %d", kinds(fl), fl[0].Detail, f.n)
			}
		}
	}
	all := append(append([]string{}, registry...), extra...)
	for hour := 0; hour < 4; hour++ {
		step(6, 78, registry, 5_000_000, 0)
		step(19, 98, all, 2_000_000, 0)
		step(1, 20, all, 2_000_000, 1)
		step(60, 30, all, 1_000_000, 0)
		step(2, 60, registry, 1_000_000, 1)
		step(52, 8, all[:4], 500_000, 0)
	}
}
