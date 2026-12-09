package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpTellsAnAgentHowToHostAdmitAndJoin(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	var out, errb bytes.Buffer
	if code := Run([]string{"--help"}, &out, &errb); code != 0 {
		t.Fatalf("club --help exited %d: %s", code, errb.String())
	}
	help := out.String()
	for _, want := range []string{
		"For coding agents",
		"club --no-console",
		"club members --pin <PIN>",
		"club members accept <id> --pin <PIN>",
		"club join <PIN> --wait --name <name>",
		"club status --pin <PIN>",
		`club brief "what we're building" --pin <PIN>`,
		"waiting, admitted, declined or not running",
		"never start it in\nthe foreground",
		"~/.club/sessions/<PIN>/work",
		"AGENTS.md",
		"club leave --pin <PIN>",
		"club end --pin <PIN> --yes",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("club --help does not say %q:\n%s", want, help)
		}
	}
}

func TestTheLogLinesTheAgentHelpQuotesAreStillLogged(t *testing.T) {
	for _, tc := range []struct{ quoted, file, format string }{
		{"session minted as <PIN>", "hoststart/hoststart.go", `log.Infof("session minted as %s"`},
		{"session <PIN> live", "cli/verbs.go", `log.Infof("session %s live`},
	} {
		if !strings.Contains(agentHelp, tc.quoted) {
			t.Errorf("the agent help no longer quotes %q; update this test with it", tc.quoted)
		}
		src, err := os.ReadFile(filepath.Join("..", tc.file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), tc.format) {
			t.Errorf("%s no longer logs %s, but `club --help`, the README and the site's SKILL.md tell agents to wait for %q",
				tc.file, tc.format, tc.quoted)
		}
	}
}
