package sandbox

import "time"

func PinPackagesForTest(pkgs []Package) (restore func()) {
	prev := pinned
	pinned = pkgs
	return func() { pinned = prev }
}

func SetProbeTimeoutsForTest(tool, srt time.Duration) (restore func()) {
	prevTool, prevSrt := toolProbeTimeout, probeTimeout
	toolProbeTimeout, probeTimeout = tool, srt
	return func() { toolProbeTimeout, probeTimeout = prevTool, prevSrt }
}
