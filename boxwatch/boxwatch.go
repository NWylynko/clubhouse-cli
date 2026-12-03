package boxwatch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

type Watcher struct {
	cpuSince time.Time
	cpuSum   float64
	cpuN     int
	seenIP   map[string]time.Time
	tx       []txPoint
}

type txPoint struct {
	at    time.Time
	bytes uint64
}

func (w *Watcher) Evaluate(o telemetry.Observation) []controlplane.BoxFlag {
	var flags []controlplane.BoxFlag
	if f, ok := w.cpu(o); ok {
		flags = append(flags, f)
	}
	if f, ok := w.fanOut(o); ok {
		flags = append(flags, f)
	}
	flags = append(flags, ports(o)...)
	if f, ok := w.bandwidth(o); ok {
		flags = append(flags, f)
	}
	if f, ok := knownTool(o); ok {
		flags = append(flags, f)
	}
	return flags
}

func (w *Watcher) cpu(o telemetry.Observation) (controlplane.BoxFlag, bool) {
	if o.BoxCPUPct < controlplane.AbuseCPUPercent || o.GitPushes > 0 {
		w.cpuSince, w.cpuSum, w.cpuN = time.Time{}, 0, 0
		return controlplane.BoxFlag{}, false
	}
	if w.cpuSince.IsZero() {
		w.cpuSince = o.At.Add(-o.Window)
	}
	w.cpuSum += o.BoxCPUPct
	w.cpuN++
	held := o.At.Sub(w.cpuSince)
	if held < controlplane.AbuseCPUFor {
		return controlplane.BoxFlag{}, false
	}
	return controlplane.BoxFlag{
		Kind: controlplane.FlagSustainedCPU,
		Detail: fmt.Sprintf("%.0f%% CPU for %d min, 0 git pushes",
			w.cpuSum/float64(w.cpuN), int(held.Minutes())),
	}, true
}

func (w *Watcher) fanOut(o telemetry.Observation) (controlplane.BoxFlag, bool) {
	if w.seenIP == nil {
		w.seenIP = map[string]time.Time{}
	}
	for _, r := range o.Remotes {
		w.seenIP[r.IP] = o.At
	}
	for ip, at := range w.seenIP {
		if o.At.Sub(at) > controlplane.AbuseFanOutWindow {
			delete(w.seenIP, ip)
		}
	}
	if len(w.seenIP) < controlplane.AbuseFanOutIPs {
		return controlplane.BoxFlag{}, false
	}
	return controlplane.BoxFlag{
		Kind: controlplane.FlagFanOut,
		Detail: fmt.Sprintf("%d distinct remote IPs in %d min",
			len(w.seenIP), int(controlplane.AbuseFanOutWindow.Minutes())),
	}, true
}

func ports(o telemetry.Observation) []controlplane.BoxFlag {
	var mail, pool int
	poolPort := 0
	for _, r := range o.Remotes {
		if r.Port == controlplane.AbuseMailPort {
			mail++
		}
		for _, p := range controlplane.AbuseMiningPorts {
			if r.Port == p {
				pool++
				poolPort = p
			}
		}
	}
	var out []controlplane.BoxFlag
	if mail > 0 {
		out = append(out, controlplane.BoxFlag{
			Kind:   controlplane.FlagMailPort,
			Detail: fmt.Sprintf("%d outbound connection(s) to port %d", mail, controlplane.AbuseMailPort),
		})
	}
	if pool > 0 {
		out = append(out, controlplane.BoxFlag{
			Kind:   controlplane.FlagMiningPool,
			Detail: fmt.Sprintf("%d outbound connection(s) to mining-pool port %d", pool, poolPort),
		})
	}
	return out
}

func (w *Watcher) bandwidth(o telemetry.Observation) (controlplane.BoxFlag, bool) {
	w.tx = append(w.tx, txPoint{at: o.At, bytes: o.TxBytes})
	keep := w.tx[:0]
	var sum uint64
	for _, p := range w.tx {
		if o.At.Sub(p.at) <= controlplane.AbuseBytesWindow {
			keep = append(keep, p)
			sum += p.bytes
		}
	}
	w.tx = keep
	if sum <= controlplane.AbuseBytesSent {
		return controlplane.BoxFlag{}, false
	}
	return controlplane.BoxFlag{
		Kind: controlplane.FlagBandwidth,
		Detail: fmt.Sprintf("%.1f GB sent in the last %d min",
			float64(sum)/1e9, int(o.At.Sub(w.tx[0].at).Minutes())+1),
	}, true
}

func knownTool(o telemetry.Observation) (controlplane.BoxFlag, bool) {
	var hit []string
	seen := map[string]bool{}
	for _, name := range o.ProcNames {
		n := strings.ToLower(name)
		for _, tool := range controlplane.AbuseKnownTools {
			if n == tool && !seen[n] {
				seen[n] = true
				hit = append(hit, n)
			}
		}
	}
	if len(hit) == 0 {
		return controlplane.BoxFlag{}, false
	}
	return controlplane.BoxFlag{
		Kind:   controlplane.FlagKnownTool,
		Detail: "process " + strings.Join(hit, ", ") + " is running",
	}, true
}

type Reporter struct {
	Watcher Watcher
	Send    func(ctx context.Context, report controlplane.BoxReport) error

	warned bool
}

func (r *Reporter) Observe(ctx context.Context, o telemetry.Observation) {
	report := controlplane.BoxReport{Sample: o.Data, Flags: r.Watcher.Evaluate(o)}
	for i, p := range o.Top {
		if i == controlplane.AbuseTopProcesses {
			break
		}
		report.Top = append(report.Top, controlplane.BoxProcess{Name: p.Name, CPUPct: p.CPUPct})
	}
	if err := r.Send(ctx, report); err != nil && !r.warned {
		logx.New("box-sampler").Warnf("reporting this box to the control plane failed: %v", err)
		r.warned = true
	}
}
