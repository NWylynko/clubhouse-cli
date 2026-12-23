package share

import "strings"

var agentEnv = []struct{ name, who string }{
	{"CLAUDECODE", "Claude Code"},
	{"CLAUDE_CODE_ENTRYPOINT", "Claude Code"},
	{"CODEX_SANDBOX", "Codex"},
	{"CODEX_SANDBOX_NETWORK_DISABLED", "Codex"},
	{"CODEX_THREAD_ID", "Codex"},
	{"CURSOR_AGENT", "Cursor"},
	{"CURSOR_TRACE_ID", "Cursor"},
	{"GEMINI_CLI", "Gemini CLI"},
	{"OPENCODE", "opencode"},
	{"AIDER_MODEL", "Aider"},
}

func AgentEnvNames() []string {
	var out []string
	for _, e := range agentEnv {
		out = append(out, e.name)
	}
	return out
}

type Getenv func(string) string

type Detection struct {
	Agent bool
	Why   string
}

func DetectAgent(getenv Getenv, stdinTTY, stdoutTTY bool) Detection {
	for _, e := range agentEnv {
		if v := strings.TrimSpace(getenv(e.name)); v != "" && v != "0" && !strings.EqualFold(v, "false") {
			return Detection{Agent: true, Why: e.who + " ($" + e.name + ")"}
		}
	}
	if v := strings.TrimSpace(getenv("CI")); v != "" && v != "0" && !strings.EqualFold(v, "false") {
		return Detection{Agent: true, Why: "a CI environment ($CI)"}
	}
	if !stdinTTY || !stdoutTTY {
		return Detection{Agent: true, Why: "no terminal"}
	}
	return Detection{}
}
