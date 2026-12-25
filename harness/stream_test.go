package harness_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/harness"
)

const grokStream = `{"type":"system","subtype":"init","apiKeySource":"login","cwd":"/tmp/x","session_id":"s1","model":"Composer 2.5 Fast"}
{"type":"user","message":{"role":"user","content":[{"type":"text","text":"scaffold it"}]},"session_id":"s1"}
{"type":"thinking","subtype":"delta","text":"Scaffolding a Vite","session_id":"s1"}
{"type":"thinking","subtype":"delta","text":" React app with the","session_id":"s1"}
{"type":"thinking","subtype":"delta","text":" ecosystem generator.","session_id":"s1"}
{"type":"thinking","subtype":"completed","session_id":"s1"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Creating the Vite + React project.\n"}]},"session_id":"s1"}
{"type":"tool_call","subtype":"started","call_id":"c1","tool_call":{"shellToolCall":{"args":{"command":"npm create vite@latest . -- --template react-ts"}}}}
{"type":"tool_call","subtype":"completed","call_id":"c1","tool_call":{"shellToolCall":{"args":{"command":"npm create vite@latest . -- --template react-ts"}}}}
{"type":"tool_call","subtype":"started","call_id":"c2","tool_call":{"editToolCall":{"args":{"path":"/tmp/x/vite.config.ts","streamContent":"export default {}"}}}}
{"type":"tool_call","subtype":"started","call_id":"c3","tool_call":{"shellToolCall":{"args":{"command":"cd /tmp/x && npm install 2>&1"}}}}
{"type":"tool_call","subtype":"completed","call_id":"c3","tool_call":{"shellToolCall":{"args":{"command":"cd /tmp/x && npm install 2>&1"}}}}
{"type":"tool_call","subtype":"completed","call_id":"c2","tool_call":{"editToolCall":{"args":{"path":"/tmp/x/vite.config.ts","streamContent":"export default {}"}}}}
{"type":"tool_call","subtype":"started","call_id":"c4","tool_call":{"function":{"name":"write","arguments":"{\"file_path\":\"/tmp/x/README.md\",\"content\":\"hi\\n\"}"}}}
{"type":"tool_call","subtype":"completed","call_id":"c4","tool_call":{"function":{"name":"write","arguments":"{\"file_path\":\"/tmp/x/README.md\",\"content\":\"hi\\n\"}"},"result":{"success":{}}}}
{"type":"result","subtype":"success","duration_ms":10369,"is_error":false,"result":"done"}
`

const claudeStream = `{"type":"system","subtype":"init","cwd":"/tmp/x","session_id":"s1","tools":["Bash","Write"]}
{"type":"assistant","message":{"model":"claude-opus-5","role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Write","input":{"file_path":"/tmp/x/a.txt","content":"a"}}]}}
{"type":"user","message":{"role":"user","content":[{"tool_use_id":"t1","type":"tool_result","content":"File created"}]}}
{"type":"assistant","message":{"model":"claude-opus-5","role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"npm install"}}]}}
{"type":"assistant","message":{"model":"claude-opus-5","role":"assistant","content":[{"type":"text","text":"Created both files."}]}}
{"is_error":false,"duration_api_ms":6480,"num_turns":3}
`

func render(t *testing.T, name harness.Name, src string) []string {
	t.Helper()
	var out []string
	c := &harness.Client{
		Name: name, Bin: string(name),
		OnEvent: func(e harness.Event) { out = append(out, e.Line()) },
		RunAgent: func(_ context.Context, _ string, _ []string, _ string, w io.Writer) error {
			_, err := io.WriteString(w, src)
			return err
		},
	}
	if err := c.Agent(context.Background(), t.TempDir(), "go", io.Discard); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGrokStreamBecomesReadableProgress(t *testing.T) {
	got := strings.Join(render(t, harness.Grok, grokStream), "\n")

	if !strings.Contains(got, "· Scaffolding a Vite React app with the ecosystem generator.") {
		t.Errorf("thinking deltas were not coalesced into one line:\n%s", got)
	}
	if !strings.Contains(got, "Creating the Vite + React project.") {
		t.Errorf("assistant prose missing:\n%s", got)
	}
	if !strings.Contains(got, "▸ shell  npm create vite@latest . -- --template react-ts") {
		t.Errorf("shell tool call missing:\n%s", got)
	}
	if !strings.Contains(got, "▸ edit   vite.config.ts") {
		t.Errorf("edit tool call missing:\n%s", got)
	}
	if !strings.Contains(got, "▸ shell  cd . && npm install 2>&1") {
		t.Errorf("the work tree was not shortened out of the command:\n%s", got)
	}
	if n := strings.Count(got, "▸ edit   README.md"); n != 1 {
		t.Errorf("a function-shaped tool call rendered %d times, want 1:\n%s", n, got)
	}
	if n := strings.Count(got, "npm create vite"); n != 1 {
		t.Errorf("tool call rendered %d times, want 1:\n%s", n, got)
	}
	for _, noise := range []string{"session_id", "apiKeySource", `"type":"result"`, "scaffold it"} {
		if strings.Contains(got, noise) {
			t.Errorf("raw stream bookkeeping %q reached the screen:\n%s", noise, got)
		}
	}
}

func TestConcurrentToolCallsAreEachRenderedOnce(t *testing.T) {
	got := strings.Join(render(t, harness.Grok, grokStream), "\n")

	for _, line := range []string{
		"▸ edit   vite.config.ts",
		"▸ shell  cd . && npm install 2>&1",
		"▸ shell  npm create vite@latest . -- --template react-ts",
	} {
		if n := strings.Count(got, line); n != 1 {
			t.Errorf("%q rendered %d times, want 1:\n%s", line, n, got)
		}
	}
}

func TestAGenuineSecondCallIsNotSwallowed(t *testing.T) {
	const repeated = `{"type":"system","subtype":"init","cwd":"/tmp/x","session_id":"s1"}
{"type":"tool_call","subtype":"started","call_id":"c1","tool_call":{"shellToolCall":{"args":{"command":"npm run build"}}}}
{"type":"tool_call","subtype":"completed","call_id":"c1","tool_call":{"shellToolCall":{"args":{"command":"npm run build"}}}}
{"type":"tool_call","subtype":"started","call_id":"c2","tool_call":{"shellToolCall":{"args":{"command":"npm run build"}}}}
{"type":"tool_call","subtype":"completed","call_id":"c2","tool_call":{"shellToolCall":{"args":{"command":"npm run build"}}}}
`
	got := strings.Join(render(t, harness.Grok, repeated), "\n")
	if n := strings.Count(got, "▸ shell  npm run build"); n != 2 {
		t.Errorf("two separate builds rendered %d times, want 2:\n%s", n, got)
	}
}

func TestClaudeStreamBecomesReadableProgress(t *testing.T) {
	got := strings.Join(render(t, harness.Claude, claudeStream), "\n")

	if !strings.Contains(got, "▸ write  a.txt") {
		t.Errorf("write tool call missing:\n%s", got)
	}
	if !strings.Contains(got, "▸ bash   npm install") {
		t.Errorf("bash tool call missing:\n%s", got)
	}
	if !strings.Contains(got, "Created both files.") {
		t.Errorf("assistant prose missing:\n%s", got)
	}
	for _, noise := range []string{"tool_use_id", "session_id", "num_turns"} {
		if strings.Contains(got, noise) {
			t.Errorf("raw stream bookkeeping %q reached the screen:\n%s", noise, got)
		}
	}
}

// Recorded from codex-cli 0.180.0 with gpt-6-luna; 0.139.0 sends the same
// command_execution and file_change items without the tool_call around them.
const codexStream = `Reading additional input from stdin. Close stdin to start the turn.
{"type":"thread.started","thread_id":"t1"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"**Planning the app**"}}
{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"I will list files."}}
{"type":"item.started","item":{"id":"item_2","type":"tool_call","tool":"exec"}}
{"type":"item.started","item":{"id":"item_3","type":"command_execution","command":"/bin/bash -lc 'cd WORK && npm install'","aggregated_output":"","exit_code":null,"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_3","type":"command_execution","command":"/bin/bash -lc 'cd WORK && npm install'","aggregated_output":"added 3 packages\n","exit_code":0,"status":"completed"}}
{"type":"item.completed","item":{"id":"item_2","type":"tool_call","tool":"exec"}}
{"type":"item.started","item":{"id":"item_4","type":"file_change","changes":[{"path":"WORK/a.txt","kind":"update"},{"path":"WORK/src/app.js","kind":"add"},{"path":"WORK/old.js","kind":"delete"}],"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_4","type":"file_change","changes":[{"path":"WORK/a.txt","kind":"update"},{"path":"WORK/src/app.js","kind":"add"},{"path":"WORK/old.js","kind":"delete"}],"status":"completed"}}
{"type":"item.completed","item":{"id":"item_5","type":"agent_message","text":"All done."}}
{"type":"turn.completed","usage":{"input_tokens":4,"output_tokens":4}}
`

func codexEvents(t *testing.T, src string) []harness.Event {
	t.Helper()
	defer harness.StubVersion("0.180.0")()
	defer harness.StubCodexSandbox("")()
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	var events []harness.Event
	c := &harness.Client{
		Name: harness.Codex, Bin: "codex",
		OnEvent: func(e harness.Event) { events = append(events, e) },
		RunAgent: func(_ context.Context, _ string, _ []string, _ string, w io.Writer) error {
			_, err := io.WriteString(w, strings.ReplaceAll(src, "WORK", dir))
			return err
		},
	}
	if err := c.Agent(context.Background(), dir, "go", io.Discard); err != nil {
		t.Fatal(err)
	}
	return events
}

func TestCodexStreamBecomesActivity(t *testing.T) {
	var lines, activity []string
	for _, e := range codexEvents(t, codexStream) {
		lines = append(lines, e.Line())
		if a := e.Activity(); a != "" {
			activity = append(activity, a)
		}
	}
	want := []string{"shell cd . && npm install", "edit a.txt", "edit src/app.js", "delete old.js"}
	if !slices.Equal(activity, want) {
		t.Errorf("activity = %q, want %q", activity, want)
	}
	wantLines := []string{
		"Reading additional input from stdin. Close stdin to start the turn.",
		"· Planning the app",
		"I will list files.",
		"▸ shell  cd . && npm install",
		"▸ edit   a.txt",
		"▸ edit   src/app.js",
		"▸ delete old.js",
		"All done.",
	}
	if !slices.Equal(lines, wantLines) {
		t.Errorf("lines =\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(wantLines, "\n"))
	}
}

func TestCodexSaysWhyItFailed(t *testing.T) {
	events := codexEvents(t, `{"type":"error","message":"Reconnecting... 1/5"}
{"type":"turn.failed","error":{"message":"You've hit your usage limit."}}
`)
	if len(events) != 2 || events[0].Text != "Reconnecting... 1/5" || events[1].Text != "You've hit your usage limit." {
		t.Fatalf("events = %+v", events)
	}
}

func TestCodexCommandsAreShownWithoutTheirShellWrapper(t *testing.T) {
	for reported, want := range map[string]string{
		`/bin/bash -lc 'ls -la'`:            "ls -la",
		`/bin/zsh -lc ls`:                   "ls",
		`bash -c "echo 'hi' \"$x\""`:        `echo 'hi' "$x"`,
		`/bin/bash -lc 'echo '"'"'hi'"'"''`: "echo 'hi'",
		`npm run build`:                     "npm run build",
	} {
		b, err := json.Marshal(reported)
		if err != nil {
			t.Fatal(err)
		}
		events := codexEvents(t, `{"type":"item.started","item":{"id":"i","type":"command_execution","command":`+string(b)+`}}`)
		if len(events) != 1 || events[0].Text != want {
			t.Errorf("%s shown as %+v, want %q", reported, events, want)
		}
	}
}

func TestCodexPlainOutputPassesThrough(t *testing.T) {
	got := render(t, harness.Codex, "running npm install\ndone\n")
	if len(got) != 2 || got[0] != "running npm install" || got[1] != "done" {
		t.Fatalf("codex passthrough = %q", got)
	}
}

func TestAgentArgsAskForAFormatThatStreams(t *testing.T) {
	agentArgv := func(t *testing.T, n harness.Name) []string {
		t.Helper()
		var saw []string
		c := &harness.Client{
			Name: n, Bin: string(n),
			RunAgent: func(_ context.Context, _ string, args []string, _ string, _ io.Writer) error {
				saw = args
				return nil
			},
		}
		if err := c.Agent(context.Background(), t.TempDir(), "go", io.Discard); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		return saw
	}

	for _, n := range harness.All {
		joined := strings.Join(agentArgv(t, n), " ")
		if strings.Contains(joined, "--output-format text") {
			t.Errorf("%s asks for buffered text output, which delivers nothing until exit: %s", n, joined)
		}
		if n == harness.Codex {
			if !strings.Contains(joined, "--json") {
				t.Errorf("codex does not request its events: %s", joined)
			}
			continue
		}
		if !strings.Contains(joined, "--output-format stream-json") {
			t.Errorf("%s does not request a streaming format: %s", n, joined)
		}
	}
	args := agentArgv(t, harness.Claude)
	if !strings.Contains(strings.Join(args, " "), "--verbose") {
		t.Errorf("claude stream-json without --verbose emits one final frame: %v", args)
	}
}

func TestDecodedEventsArriveWhileTheAgentRuns(t *testing.T) {
	dir := t.TempDir()
	gate := filepath.Join(dir, "gate")

	script := `printf '%s\n' '{"type":"tool_call","subtype":"started","call_id":"c1","tool_call":{"shellToolCall":{"args":{"command":"npm install"}}}}'; until [ -f gate ]; do :; done; printf '%s\n' '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}'`

	var mu sync.Mutex
	var lines []string
	c := &harness.Client{
		Name: harness.Grok, Bin: agentScript(t, script),
		OnEvent: func(e harness.Event) {
			mu.Lock()
			lines = append(lines, e.Line())
			mu.Unlock()
			_ = os.WriteFile(gate, []byte("go\n"), 0o644)
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.Agent(ctx, dir, "go", nil); err != nil {
		t.Fatalf("agent: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 2 || !strings.Contains(lines[0], "npm install") || !strings.Contains(lines[1], "done") {
		t.Fatalf("decoded events = %q", lines)
	}
}
