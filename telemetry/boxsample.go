package telemetry

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nwylynko/clubhouse-cli/logx"
)

const (
	EnvBoxManaged = "CLUB_BOX_MANAGED"

	eventBoxSample = "client.box.sample"

	BoxSampleEvery = 30 * time.Second

	maxSampleProcesses = 20

	clockTicksPerSecond = 100
)

var (
	smtpPorts = map[int]bool{25: true, 465: true, 587: true}
	poolPorts = map[int]bool{3333: true, 4444: true, 5555: true, 14444: true}
)

func BoxManaged() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv(EnvBoxManaged)), ModeOn)
}

func EmitBoxSample(data map[string]any) {
	em, cfg := member()
	if !em.Enabled() {
		return
	}
	em.Emit(eventBoxSample, Event{
		PIN: cfg.PIN, SessionUID: cfg.SessionUID, Member: cfg.MemberID,
		Component: "box", Data: data,
	})
}

type BoxSampler struct {
	Root      string
	Every     time.Duration
	Now       func() time.Time
	GitPushes func() int64
	Emit      func(map[string]any)

	prev *sampleState
}

type sampleState struct {
	at        time.Time
	busy      uint64
	total     uint64
	procJiffy map[int]uint64
	rx, tx    uint64
	pushes    int64
}

type procSample struct {
	pid    int
	name   string
	jiffy  uint64
	cpuPct float64
}

func (s *BoxSampler) root() string {
	if s.Root != "" {
		return s.Root
	}
	return "/proc"
}

func (s *BoxSampler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *BoxSampler) Run(ctx context.Context) {
	every := s.Every
	if every <= 0 {
		every = BoxSampleEvery
	}
	emit := s.Emit
	if emit == nil {
		emit = EmitBoxSample
	}
	log := logx.New("box-sampler")
	warned := false
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		data, ok, err := s.Sample()
		switch {
		case err != nil:
			if !warned {
				log.Warnf("sampling what this box is doing failed: %v", err)
				warned = true
			}
		case ok:
			emit(data)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *BoxSampler) Sample() (data map[string]any, ok bool, err error) {
	now := s.now()
	busy, total, cpus, err := readCPUTotals(filepath.Join(s.root(), "stat"))
	if err != nil {
		return nil, false, err
	}
	procs := readProcesses(s.root())
	rx, tx := readNetBytes(filepath.Join(s.root(), "net", "dev"))
	var pushes int64
	if s.GitPushes != nil {
		pushes = s.GitPushes()
	}
	cur := &sampleState{at: now, busy: busy, total: total, procJiffy: map[int]uint64{}, rx: rx, tx: tx, pushes: pushes}
	for _, p := range procs {
		cur.procJiffy[p.pid] = p.jiffy
	}
	prev := s.prev
	s.prev = cur
	if prev == nil {
		return nil, false, nil
	}

	window := now.Sub(prev.at).Seconds()
	if window <= 0 {
		return nil, false, nil
	}
	overall := 0.0
	if cur.total > prev.total {
		overall = float64(cur.busy-prev.busy) / float64(cur.total-prev.total) * 100
	}
	for i := range procs {
		was := prev.procJiffy[procs[i].pid]
		if procs[i].jiffy >= was {
			procs[i].cpuPct = float64(procs[i].jiffy-was) / (clockTicksPerSecond * window) * 100
		}
	}
	sort.Slice(procs, func(i, j int) bool {
		if procs[i].cpuPct != procs[j].cpuPct {
			return procs[i].cpuPct > procs[j].cpuPct
		}
		return procs[i].name < procs[j].name
	})
	top := procs
	if len(top) > maxSampleProcesses {
		top = top[:maxSampleProcesses]
	}
	list := make([]map[string]any, 0, len(top))
	for _, p := range top {
		list = append(list, map[string]any{"pid": p.pid, "name": p.name, "cpuPct": round1(p.cpuPct)})
	}

	conns := readConnections(s.root())
	gitDelta := pushes - prev.pushes
	if gitDelta < 0 {
		gitDelta = 0
	}
	return map[string]any{
		"windowSeconds":     round1(window),
		"cpus":              cpus,
		"cpuPct":            round1(overall),
		"processCount":      len(procs),
		"processes":         list,
		"outboundConns":     conns.outbound,
		"distinctRemoteIPs": conns.distinct,
		"smtpConns":         conns.smtp,
		"miningPoolConns":   conns.pool,
		"badPortConns":      conns.badPorts,
		"rxBytes":           delta(cur.rx, prev.rx),
		"txBytes":           delta(cur.tx, prev.tx),
		"gitActivity":       gitDelta > 0,
		"gitPushes":         gitDelta,
	}, true, nil
}

func delta(cur, prev uint64) uint64 {
	if cur < prev {
		return 0
	}
	return cur - prev
}

func round1(f float64) float64 {
	return float64(int64(f*10+0.5)) / 10
}

func readCPUTotals(path string) (busy, total uint64, cpus int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		if fields[0] != "cpu" {
			cpus++
			continue
		}
		var v [8]uint64
		for i := 0; i < 8 && i+1 < len(fields); i++ {
			v[i], _ = strconv.ParseUint(fields[i+1], 10, 64)
		}
		for _, x := range v {
			total += x
		}
		busy = total - v[3] - v[4]
	}
	if cpus == 0 {
		cpus = 1
	}
	return busy, total, cpus, sc.Err()
}

func readProcesses(root string) []procSample {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []procSample
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		dir := filepath.Join(root, e.Name())
		stat, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			continue
		}
		jiffy, ok := parseStatJiffies(string(stat))
		if !ok {
			continue
		}
		comm, err := os.ReadFile(filepath.Join(dir, "comm"))
		if err != nil {
			continue
		}
		out = append(out, procSample{pid: pid, name: strings.TrimSpace(string(comm)), jiffy: jiffy})
	}
	return out
}

func parseStatJiffies(stat string) (uint64, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	fields := strings.Fields(stat[i+1:])
	if len(fields) < 13 {
		return 0, false
	}
	u, err1 := strconv.ParseUint(fields[11], 10, 64)
	k, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return u + k, true
}

func readNetBytes(path string) (rx, tx uint64) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, rest, found := strings.Cut(sc.Text(), ":")
		if !found {
			continue
		}
		if strings.TrimSpace(name) == "lo" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(fields[0], 10, 64)
		t, _ := strconv.ParseUint(fields[8], 10, 64)
		rx += r
		tx += t
	}
	return rx, tx
}

type connSummary struct {
	outbound, distinct, smtp, pool int
	badPorts                       map[string]int
}

type tcpRow struct {
	state      string
	localPort  int
	remote     net.IP
	remotePort int
}

func readConnections(root string) connSummary {
	var rows []tcpRow
	for _, name := range []string{"tcp", "tcp6"} {
		rows = append(rows, readTCP(filepath.Join(root, "net", name))...)
	}
	listening := map[int]bool{}
	for _, r := range rows {
		if r.state == "0A" {
			listening[r.localPort] = true
		}
	}
	sum := connSummary{badPorts: map[string]int{}}
	remotes := map[string]bool{}
	for _, r := range rows {
		if r.state != "01" || listening[r.localPort] || r.remote == nil ||
			r.remote.IsLoopback() || r.remote.IsUnspecified() {
			continue
		}
		sum.outbound++
		remotes[r.remote.String()] = true
		switch {
		case smtpPorts[r.remotePort]:
			sum.smtp++
			sum.badPorts[strconv.Itoa(r.remotePort)]++
		case poolPorts[r.remotePort]:
			sum.pool++
			sum.badPorts[strconv.Itoa(r.remotePort)]++
		}
	}
	sum.distinct = len(remotes)
	return sum
}

func readTCP(path string) []tcpRow {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var rows []tcpRow
	sc := bufio.NewScanner(f)
	sc.Scan()
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		_, lport, ok1 := parseHexAddr(fields[1])
		rip, rport, ok2 := parseHexAddr(fields[2])
		if !ok1 || !ok2 {
			continue
		}
		rows = append(rows, tcpRow{state: strings.ToUpper(fields[3]), localPort: lport, remote: rip, remotePort: rport})
	}
	return rows
}

func parseHexAddr(s string) (net.IP, int, bool) {
	host, port, found := strings.Cut(s, ":")
	if !found {
		return nil, 0, false
	}
	p, err := strconv.ParseUint(port, 16, 16)
	if err != nil {
		return nil, 0, false
	}
	switch len(host) {
	case 8:
		b, ok := hexBytes(host)
		if !ok {
			return nil, 0, false
		}
		return net.IPv4(b[3], b[2], b[1], b[0]), int(p), true
	case 32:
		b, ok := hexBytes(host)
		if !ok {
			return nil, 0, false
		}
		ip := make(net.IP, 16)
		for w := 0; w < 4; w++ {
			for i := 0; i < 4; i++ {
				ip[w*4+i] = b[w*4+3-i]
			}
		}
		if v4 := ip.To4(); v4 != nil {
			return v4, int(p), true
		}
		return ip, int(p), true
	}
	return nil, 0, false
}

func hexBytes(s string) ([]byte, bool) {
	out := make([]byte, len(s)/2)
	for i := range out {
		v, err := strconv.ParseUint(s[2*i:2*i+2], 16, 8)
		if err != nil {
			return nil, false
		}
		out[i] = byte(v)
	}
	return out, true
}
