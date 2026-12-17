package detect_test

import (
	"testing"

	"github.com/nwylynko/clubhouse-cli/detect"
)

func TestProbeAndDefault(t *testing.T) {
	p := detect.Probe()
	if p.NumCPU < 1 {
		t.Fatal("NumCPU")
	}
	_ = p.DefaultStack()
}

func TestRankPrefersRuntimeAndAC(t *testing.T) {
	profiles := []detect.Profile{
		{Hostname: "battery-no-rt", OnBattery: true, HasRuntime: false, NumCPU: 8, MemMB: 16000},
		{Hostname: "ac-with-rt", OnBattery: false, HasRuntime: true, NumCPU: 4, MemMB: 8000},
		{Hostname: "battery-with-rt", OnBattery: true, HasRuntime: true, NumCPU: 8, MemMB: 16000},
	}
	ranked := detect.Rank(profiles)
	if ranked[0].Hostname != "ac-with-rt" && ranked[0].Hostname != "battery-with-rt" {
		t.Fatalf("expected a runtime machine first, got %+v", ranked[0])
	}
	if ranked[len(ranked)-1].Hostname != "battery-no-rt" {
		t.Fatalf("no-runtime should rank last, got order %#v", names(ranked))
	}
}

func names(ps []detect.Profile) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Hostname
	}
	return out
}
