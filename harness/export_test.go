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

func StubHostSandbox(why, fix string) (restore func()) {
	prev := hostSandbox
	hostSandbox = func(context.Context, Name, string, func(string) (string, error)) (string, string) { return why, fix }
	return func() { hostSandbox = prev }
}

func StubUserNamespace(problem string) (restore func()) {
	prev := probeUserNamespace
	probeUserNamespace = func(context.Context, string) string { return problem }
	return func() { probeUserNamespace = prev }
}

func StubCodexSandbox(why string) (restore func()) {
	prev := checkCodexSandbox
	checkCodexSandbox = func(context.Context, Name, string, string, []string) string { return why }
	return func() { checkCodexSandbox = prev }
}

var CodexSandboxReason = codexSandboxReason

func StubGOOS(goos string) (restore func()) {
	prev := hostGOOS
	hostGOOS = goos
	return func() { hostGOOS = prev }
}
