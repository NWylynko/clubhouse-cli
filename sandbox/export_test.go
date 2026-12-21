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

func SetDetectRetryForTest(d time.Duration) (restore func()) {
	prev := detectRetry
	detectRetry = d
	return func() { detectRetry = prev }
}

func SweepAfterForTest(d time.Duration) (restore func()) {
	prev := staleInstallAge
	staleInstallAge = d
	return func() { staleInstallAge = prev }
}

func TempDirsFrom(in []string) []string { return tempDirs(in) }
