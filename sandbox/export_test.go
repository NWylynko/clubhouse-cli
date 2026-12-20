package sandbox

func PinPackagesForTest(pkgs []Package) (restore func()) {
	prev := pinned
	pinned = pkgs
	return func() { pinned = prev }
}
