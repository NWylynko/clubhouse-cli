package harness

import "context"

func StubVersion(v string) (restore func()) {
	prev := probeVersion
	probeVersion = func(context.Context, string) string { return v + " (Claude Code)" }
	versionMu.Lock()
	versionCache = map[string]string{}
	versionMu.Unlock()
	return func() { probeVersion = prev }
}

var SandboxUnavailable = sandboxUnavailable
