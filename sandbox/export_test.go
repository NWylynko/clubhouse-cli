package sandbox

import (
	"context"
	"os"
	"time"
)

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

func SweepAfterForTest(d time.Duration) (restore func()) {
	prev := staleInstallAge
	staleInstallAge = d
	return func() { staleInstallAge = prev }
}

func IgnoreContainerForTest() (restore func()) { return SetContainerCheckForTest(false) }

func SetContainerCheckForTest(on bool) (restore func()) {
	prev := checkContainer
	checkContainer = on
	return func() { checkContainer = prev }
}

func UseSrtPackageForTest(dir string) (restore func()) {
	prev := srtPackageOverride
	srtPackageOverride = dir
	return func() { srtPackageOverride = prev }
}

func ResetDevForTest() {
	dev.mu.Lock()
	dev.installed, dev.noted, dev.reports = nil, nil, nil
	dev.mu.Unlock()
	detectMu.Lock()
	detectCache = map[string]detected{}
	detectMu.Unlock()
}

func SetDevInstallBudgetForTest(d time.Duration) (restore func()) {
	prev := devInstallBudget
	devInstallBudget = d
	return func() { devInstallBudget = prev }
}

func InstallWithoutTheProcessLockForTest(ctx context.Context, clubHome string) error {
	return install(ctx, clubHome)
}

func DevPolicyFileForTest(spec DevSpec) ([]byte, error) {
	file, err := writeDevPolicy(spec)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(file)
}

func SetDarwinUserTempDirForTest(f func() string) (restore func()) {
	prev := darwinUserTempDir
	darwinUserTempDir = f
	return func() { darwinUserTempDir = prev }
}
