package controlplane

import "time"

const (
	AbuseCPUPercent = 90.0
	AbuseCPUFor     = 10 * time.Minute

	AbuseFanOutIPs    = 50
	AbuseFanOutWindow = 5 * time.Minute

	AbuseMailPort = 25

	AbuseBytesSent   = 2_000_000_000
	AbuseBytesWindow = time.Hour

	AbuseAlertEvery = 10 * time.Minute

	AbuseTopProcesses = 3

	AbuseDetailMax = 200
	AbuseFlagsMax  = 8
)

var (
	AbuseMiningPorts = []int{3333, 4444, 5555, 14444}

	AbuseKnownTools = []string{
		"xmrig", "xmr-stak", "minerd", "cpuminer", "cgminer", "bfgminer", "ethminer",
		"masscan", "zmap", "zgrab", "nmap", "hping3", "hydra",
	}
)

const (
	FlagSustainedCPU = "sustained-cpu"
	FlagFanOut       = "fan-out"
	FlagMailPort     = "mail-port"
	FlagMiningPool   = "mining-pool"
	FlagBandwidth    = "bandwidth"
	FlagKnownTool    = "known-tool"
)

var AbuseFlagKinds = []string{
	FlagSustainedCPU, FlagFanOut, FlagMailPort, FlagMiningPool, FlagBandwidth, FlagKnownTool,
}

type BoxFlag struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

type BoxProcess struct {
	Name   string  `json:"name"`
	CPUPct float64 `json:"cpuPct"`
}

type BoxReport struct {
	Sample map[string]any `json:"sample,omitempty"`
	Flags  []BoxFlag      `json:"flags,omitempty"`
	Top    []BoxProcess   `json:"top,omitempty"`
}
