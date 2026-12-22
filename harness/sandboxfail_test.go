package harness_test

import (
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func TestSandboxFailuresAreRecognisedAndOtherErrorsAreNot(t *testing.T) {
	for out, want := range map[string]string{
		"Error: sandbox required but unavailable: socat not installed · install it\nmore":                                        "socat not installed · install it",
		`{"type":"user","content":"Sandbox is required but failed to initialize: bwrap: setting up uid map: Permission denied"}`: "bwrap: setting up uid map: Permission denied",
		`Sandbox is required but stopped being available in this session: proxy exited\n`:                                        "proxy exited",
		"npm ERR! esbuild failed to initialize: missing binary":                                                                  "",
		"all good": "",
	} {
		if got := harness.SandboxUnavailable(out); got != want {
			t.Errorf("%q: got %q, want %q", out, got, want)
		}
	}
}
