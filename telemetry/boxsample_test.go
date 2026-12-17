package telemetry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

const secretArgv = "sk-ant-SECRET-on-a-command-line"

type fakeProc struct {
	root string
	t    *testing.T
}

func newFakeProc(t *testing.T) *fakeProc {
	t.Helper()
	f := &fakeProc{root: t.TempDir(), t: t}
	if err := os.MkdirAll(filepath.Join(f.root, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fakeProc) write(rel, body string) {
	f.t.Helper()
	p := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeProc) cpu(user, idle uint64) {
	f.write("stat", fmt.Sprintf("cpu  %d 0 0 %d 0 0 0 0 0 0\ncpu0 %d 0 0 %d 0 0 0 0 0 0\ncpu1 0 0 0 0 0 0 0 0 0 0\n", user, idle, user, idle))
}

func (f *fakeProc) proc(pid int, name string, utime, stime uint64) {
	f.write(fmt.Sprintf("%d/stat", pid),
		fmt.Sprintf("%d (%s) S 1 1 1 0 -1 4194560 0 0 0 0 %d %d 0 0 20 0 1 0 100 0 0 0\n", pid, "weird ) name", utime, stime))
	f.write(fmt.Sprintf("%d/comm", pid), name+"\n")
	f.write(fmt.Sprintf("%d/cmdline", pid), "node\x00--api-key\x00"+secretArgv+"\x00")
}

func (f *fakeProc) net(rxBytes, txBytes uint64) {
	f.write("net/dev", fmt.Sprintf(`Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 9999999 10 0 0 0 0 0 0 9999999 10 0 0 0 0 0 0
  eth0: %d 10 0 0 0 0 0 0 %d 10 0 0 0 0 0 0
`, rxBytes, txBytes))
}

const tcpHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

func tcpRow(local, remote, state string) string {
	return fmt.Sprintf("   0: %s %s %s 00000000:00000000 00:00000000 00000000     0        0 1 1 0000000000000000 100 0 0 10 0\n", local, remote, state)
}

func (f *fakeProc) tcp(rows ...string) {
	f.write("net/tcp", tcpHeader+strings.Join(rows, ""))
}

func ip4(a, b, c, d int, port int) string {
	return fmt.Sprintf("%02X%02X%02X%02X:%04X", d, c, b, a, port)
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func sampler(f *fakeProc, c *clock, pushes *int64) *telemetry.BoxSampler {
	return &telemetry.BoxSampler{Root: f.root, Now: c.now, GitPushes: func() int64 {
		if pushes == nil {
			return 0
		}
		return *pushes
	}}
}

func TestTheFirstSampleIsOnlyABaselineAndTheSecondReportsTheWindow(t *testing.T) {
	f := newFakeProc(t)
	c := &clock{time.Unix(1000, 0)}
	var pushes int64
	s := sampler(f, c, &pushes)

	f.cpu(1000, 9000)
	f.proc(10, "club", 100, 0)
	f.proc(11, "node", 0, 0)
	f.net(5000, 7000)
	f.tcp()
	if _, ok, err := s.Sample(); err != nil || ok {
		t.Fatalf("baseline = ok %v err %v, want a silent baseline", ok, err)
	}

	c.t = c.t.Add(30 * time.Second)
	f.cpu(1100, 9200)
	f.proc(10, "club", 110, 0)
	f.proc(11, "node", 1200, 300)
	f.net(5000+4096, 7000+1024)
	pushes = 3
	got, ok, err := s.Sample()
	if err != nil || !ok {
		t.Fatalf("second sample: ok %v err %v", ok, err)
	}

	if got["windowSeconds"] != 30.0 {
		t.Errorf("windowSeconds = %v", got["windowSeconds"])
	}
	if got["cpus"] != 2 {
		t.Errorf("cpus = %v, want 2", got["cpus"])
	}
	if got["cpuPct"] != 33.3 {
		t.Errorf("overall cpuPct = %v, want 33.3 (100 busy of 300 jiffies)", got["cpuPct"])
	}
	procs := got["processes"].([]map[string]any)
	if got["processCount"] != 2 || len(procs) != 2 {
		t.Fatalf("processes = %v (count %v)", procs, got["processCount"])
	}
	if procs[0]["name"] != "node" || procs[0]["cpuPct"] != 50.0 {
		t.Errorf("busiest process = %v, want node at 50%% of one core (1500 jiffies in 30s)", procs[0])
	}
	if procs[1]["name"] != "club" || procs[1]["cpuPct"] != 0.3 {
		t.Errorf("second process = %v, want club at 0.3%%", procs[1])
	}
	if got["rxBytes"] != uint64(4096) || got["txBytes"] != uint64(1024) {
		t.Errorf("bytes = rx %v tx %v, want 4096 / 1024 (loopback excluded)", got["rxBytes"], got["txBytes"])
	}
	if got["gitActivity"] != true || got["gitPushes"] != int64(3) {
		t.Errorf("git activity = %v / %v", got["gitActivity"], got["gitPushes"])
	}

	c.t = c.t.Add(30 * time.Second)
	again, ok, _ := s.Sample()
	if !ok || again["gitActivity"] != false || again["rxBytes"] != uint64(0) {
		t.Errorf("a quiet window reported activity: %v", again)
	}
}

func TestNamesComeFromCommAndNeverFromTheCommandLine(t *testing.T) {
	f := newFakeProc(t)
	c := &clock{time.Unix(1000, 0)}
	var pushes int64
	s := sampler(f, c, &pushes)
	f.cpu(0, 100)
	f.proc(7, "node", 1, 1)
	f.net(0, 0)
	f.tcp()
	s.Sample()
	c.t = c.t.Add(30 * time.Second)
	got, ok, err := s.Sample()
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), secretArgv) || strings.Contains(string(raw), "api-key") {
		t.Fatalf("a command line reached the sample: %s", raw)
	}
	if !strings.Contains(string(raw), `"name":"node"`) {
		t.Fatalf("the process name is missing: %s", raw)
	}

	src, err := os.ReadFile("../../clubhouse-cli/telemetry/boxsample.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "cmd"+"line") {
		t.Fatal("the sampler source mentions the command-line file — it must never read it")
	}
}

func TestOutboundConnectionsAreCountedAndTheBadPortsAreFlagged(t *testing.T) {
	f := newFakeProc(t)
	c := &clock{time.Unix(1000, 0)}
	var pushes int64
	s := sampler(f, c, &pushes)
	f.cpu(0, 100)
	f.net(0, 0)
	f.tcp()
	s.Sample()

	c.t = c.t.Add(30 * time.Second)
	f.cpu(0, 200)
	f.tcp(
		tcpRow(ip4(0, 0, 0, 0, 8080), ip4(0, 0, 0, 0, 0), "0A"),
		tcpRow(ip4(10, 0, 0, 5, 8080), ip4(203, 0, 113, 50, 40000), "01"),
		tcpRow(ip4(10, 0, 0, 5, 40001), ip4(198, 51, 100, 1, 443), "01"),
		tcpRow(ip4(10, 0, 0, 5, 40002), ip4(198, 51, 100, 1, 443), "01"),
		tcpRow(ip4(10, 0, 0, 5, 40003), ip4(192, 0, 2, 25, 25), "01"),
		tcpRow(ip4(10, 0, 0, 5, 40004), ip4(192, 0, 2, 26, 587), "01"),
		tcpRow(ip4(10, 0, 0, 5, 40005), ip4(192, 0, 2, 27, 465), "01"),
		tcpRow(ip4(10, 0, 0, 5, 40006), ip4(192, 0, 2, 28, 3333), "01"),
		tcpRow(ip4(10, 0, 0, 5, 40007), ip4(192, 0, 2, 28, 14444), "01"),
		tcpRow(ip4(10, 0, 0, 5, 40008), ip4(192, 0, 2, 29, 4444), "06"),
		tcpRow(ip4(127, 0, 0, 1, 40009), ip4(127, 0, 0, 1, 5432), "01"),
	)
	f.write("net/tcp6", tcpHeader+tcpRow(
		"0000000000000000FFFF00000100000A:9C40", "0000000000000000FFFF0000010000C0:0050", "01"))
	got, ok, err := s.Sample()
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if got["outboundConns"] != 8 {
		t.Errorf("outboundConns = %v, want 8 (the listener's inbound peer, the loopback pair and the non-established row are not outbound, the v6-mapped one is)", got["outboundConns"])
	}
	if got["distinctRemoteIPs"] != 6 {
		t.Errorf("distinctRemoteIPs = %v, want 6", got["distinctRemoteIPs"])
	}
	if got["smtpConns"] != 3 || got["miningPoolConns"] != 2 {
		t.Errorf("smtp %v / pool %v, want 3 / 2", got["smtpConns"], got["miningPoolConns"])
	}
	bad := got["badPortConns"].(map[string]int)
	want := map[string]int{"25": 1, "587": 1, "465": 1, "3333": 1, "14444": 1}
	for k, v := range want {
		if bad[k] != v {
			t.Errorf("badPortConns[%s] = %d, want %d (%v)", k, bad[k], v, bad)
		}
	}
}

func TestOnlyTheBusiestProcessesAreListedButAllAreCounted(t *testing.T) {
	f := newFakeProc(t)
	c := &clock{time.Unix(1000, 0)}
	var pushes int64
	s := sampler(f, c, &pushes)
	f.cpu(0, 100)
	f.net(0, 0)
	f.tcp()
	for pid := 1; pid <= 60; pid++ {
		f.proc(pid, fmt.Sprintf("p%02d", pid), 0, 0)
	}
	s.Sample()
	c.t = c.t.Add(30 * time.Second)
	for pid := 1; pid <= 60; pid++ {
		f.proc(pid, fmt.Sprintf("p%02d", pid), uint64(pid), 0)
	}
	got, _, _ := s.Sample()
	procs := got["processes"].([]map[string]any)
	if got["processCount"] != 60 || len(procs) != 20 {
		t.Fatalf("count %v, listed %d, want 60 and 20", got["processCount"], len(procs))
	}
	if procs[0]["name"] != "p60" {
		t.Errorf("top process = %v, want p60", procs[0])
	}
}

func TestTheSamplerEmitsEveryIntervalAndStopsWhenAskedTo(t *testing.T) {
	f := newFakeProc(t)
	f.cpu(0, 100)
	f.net(0, 0)
	f.tcp()
	f.proc(1, "club", 0, 0)
	got := make(chan map[string]any, 10)
	var pushes int64
	s := &telemetry.BoxSampler{
		Root: f.root, Every: 20 * time.Millisecond, GitPushes: func() int64 { return pushes },
		Emit: func(d map[string]any) { got <- d },
	}
	ctx, cancel := contextWithCancel()
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	for i := 0; i < 3; i++ {
		select {
		case <-got:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d sample(s) arrived", i)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the sampler kept running after its context ended")
	}
}

func TestSamplingTheRealProcCostsFarLessThanOnePercentOfACore(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc on this machine")
	}
	s := &telemetry.BoxSampler{}
	if _, _, err := s.Sample(); err != nil {
		t.Fatal(err)
	}
	const n = 5
	start := time.Now()
	for i := 0; i < n; i++ {
		if _, _, err := s.Sample(); err != nil {
			t.Fatal(err)
		}
	}
	per := time.Since(start) / n
	budget := telemetry.BoxSampleEvery / 100
	if per > budget {
		t.Fatalf("one sample takes %v; 1%% of a core over %v is %v", per, telemetry.BoxSampleEvery, budget)
	}
}

func TestASampleBecomesAClientBoxSampleRowOnlyWhenTheMemberRecords(t *testing.T) {
	ing := startClientIngest(t)
	prev := logx.SetOutput(&bytes.Buffer{})
	defer logx.SetOutput(prev)
	optedIn(t, ing)

	telemetry.EmitBoxSample(map[string]any{"cpuPct": 12.5, "processes": []map[string]any{{"name": "node"}}})
	rows := ing.waitFor(t, "the sample row", func(got []telemetry.Envelope) bool {
		return len(named(got, "client.box.sample")) == 1
	})
	e := named(rows, "client.box.sample")[0]
	if e.PIN != "cli001" || e.Member != "m_laptop" || e.Component != "box" || e.Data["cpuPct"] != 12.5 {
		t.Fatalf("row = %+v", e)
	}
}

func TestOnlyAnExplicitProvisionerFlagMakesABoxSampled(t *testing.T) {
	for value, want := range map[string]bool{"": false, "on": true, "ON": true, "off": false, "1": false, "none": false} {
		t.Setenv(telemetry.EnvBoxManaged, value)
		if got := telemetry.BoxManaged(); got != want {
			t.Errorf("%s=%q → BoxManaged %v, want %v", telemetry.EnvBoxManaged, value, got, want)
		}
	}
}

func contextWithCancel() (context.Context, context.CancelFunc) {
	return context.WithCancel(context.Background())
}

func TestTheObservationHoldsEverythingTheAbuseRulesNeedAndNothingFromACommandLine(t *testing.T) {
	f := newFakeProc(t)
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	f.cpu(1000, 9000)
	f.net(0, 0)
	f.proc(10, "node", 0, 0)
	f.proc(11, "xmrig", 0, 0)
	for i := 12; i < 40; i++ {
		f.proc(i, fmt.Sprintf("worker%d", i), 0, 0)
	}
	f.tcp(tcpRow(ip4(10, 0, 0, 5, 40000), ip4(203, 0, 113, 7, 25), "01"))
	s := sampler(f, c, nil)
	if _, ok, err := s.SampleObservation(); err != nil || ok {
		t.Fatalf("baseline = ok %v err %v", ok, err)
	}

	c.t = c.t.Add(30 * time.Second)
	f.cpu(1000+3000, 9000)
	f.proc(11, "xmrig", 2900, 0)
	f.net(0, 5000)
	f.tcp(
		tcpRow(ip4(10, 0, 0, 5, 40000), ip4(203, 0, 113, 7, 25), "01"),
		tcpRow(ip4(10, 0, 0, 5, 40001), ip4(203, 0, 113, 8, 3333), "02"),
		tcpRow(ip4(10, 0, 0, 5, 40002), ip4(203, 0, 113, 9, 443), "06"),
		tcpRow(ip4(10, 0, 0, 5, 40003), ip4(203, 0, 113, 10, 443), "08"),
		tcpRow(ip4(10, 0, 0, 5, 40004), ip4(127, 0, 0, 1, 25), "01"),
		tcpRow(ip4(10, 0, 0, 5, 3000), ip4(0, 0, 0, 0, 0), "0A"),
		tcpRow(ip4(10, 0, 0, 5, 3000), ip4(203, 0, 113, 11, 51000), "01"),
	)
	got, ok, err := s.SampleObservation()
	if err != nil || !ok {
		t.Fatalf("second sample ok=%v err=%v", ok, err)
	}

	want := map[telemetry.Remote]bool{
		{IP: "203.0.113.7", Port: 25}: true, {IP: "203.0.113.8", Port: 3333}: true, {IP: "203.0.113.9", Port: 443}: true,
	}
	if len(got.Remotes) != len(want) {
		t.Fatalf("remotes = %+v, want exactly an established, a SYN_SENT and a TIME_WAIT outbound connection (not CLOSE_WAIT, loopback, or a client of the listening port)", got.Remotes)
	}
	for _, r := range got.Remotes {
		if !want[r] {
			t.Errorf("unexpected remote %+v", r)
		}
	}
	if len(got.ProcNames) != 30 {
		t.Errorf("ProcNames has %d entries; the known-tool rule needs every process, not just the 20 listed", len(got.ProcNames))
	}
	if got.Top[0].Name != "xmrig" || got.TxBytes != 5000 || got.Window != 30*time.Second {
		t.Errorf("observation = top %+v tx %d window %s", got.Top[:1], got.TxBytes, got.Window)
	}
	if strings.Contains(fmt.Sprintf("%+v", got), secretArgv) {
		t.Error("a command-line argument reached the observation")
	}
	if outbound := got.Data["outboundConns"]; outbound != 1 {
		t.Errorf("the recorded outboundConns = %v: the recorded sample must still count established connections only", outbound)
	}
}

func TestBoxCPUPrefersTheContainersCgroupAndFallsBackToProcStat(t *testing.T) {
	f := newFakeProc(t)
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	f.cpu(1000, 9000)
	f.net(0, 0)
	f.proc(10, "node", 0, 0)
	f.write("cgroup/cpu.stat", "usage_usec 1000000\nuser_usec 900000\n")
	f.write("cgroup/cpu.max", "200000 100000\n")
	s := sampler(f, c, nil)
	s.CgroupRoot = filepath.Join(f.root, "cgroup")
	if _, _, err := s.SampleObservation(); err != nil {
		t.Fatal(err)
	}

	c.t = c.t.Add(30 * time.Second)
	f.cpu(1000+300, 9000+9700)
	f.write("cgroup/cpu.stat", "usage_usec 55000000\n")
	obs, ok, err := s.SampleObservation()
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if obs.BoxCPUPct != 90 {
		t.Errorf("BoxCPUPct = %v, want 90 (54 CPU-seconds of a 2-CPU allowance over 30s) rather than the host-wide /proc/stat figure %v", obs.BoxCPUPct, obs.Data["cpuPct"])
	}

	g := newFakeProc(t)
	g.cpu(1000, 9000)
	g.net(0, 0)
	g.proc(10, "node", 0, 0)
	c2 := &clock{t: time.Unix(1_700_000_000, 0)}
	s2 := sampler(g, c2, nil)
	s2.CgroupRoot = filepath.Join(g.root, "no-cgroup")
	if _, _, err := s2.SampleObservation(); err != nil {
		t.Fatal(err)
	}
	c2.t = c2.t.Add(30 * time.Second)
	g.cpu(1000+500, 9000+500)
	obs, _, _ = s2.SampleObservation()
	if obs.BoxCPUPct != 50 {
		t.Errorf("without a cgroup BoxCPUPct = %v, want /proc/stat's 50", obs.BoxCPUPct)
	}
}

func TestTheSamplesPortListsAgreeWithTheAbuseConstants(t *testing.T) {
	for _, port := range controlplane.AbuseMiningPorts {
		f := newFakeProc(t)
		c := &clock{t: time.Unix(1_700_000_000, 0)}
		f.cpu(1, 1)
		f.net(0, 0)
		f.proc(10, "node", 0, 0)
		f.tcp()
		s := sampler(f, c, nil)
		s.Sample()
		c.t = c.t.Add(30 * time.Second)
		f.tcp(tcpRow(ip4(10, 0, 0, 5, 40000), ip4(203, 0, 113, 7, port), "01"))
		data, ok, _ := s.Sample()
		if !ok || data["miningPoolConns"] != 1 {
			t.Errorf("recorded sample does not count port %d as a mining-pool port: %v", port, data["miningPoolConns"])
		}
	}
	f := newFakeProc(t)
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	f.cpu(1, 1)
	f.net(0, 0)
	f.proc(10, "node", 0, 0)
	f.tcp()
	s := sampler(f, c, nil)
	s.Sample()
	c.t = c.t.Add(30 * time.Second)
	f.tcp(tcpRow(ip4(10, 0, 0, 5, 40000), ip4(203, 0, 113, 7, controlplane.AbuseMailPort), "01"))
	if data, _, _ := s.Sample(); data["smtpConns"] != 1 {
		t.Errorf("recorded sample does not count the abuse mail port %d", controlplane.AbuseMailPort)
	}
}
