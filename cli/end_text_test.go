package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/update"
)

func TestEveryClubEndMessageSaysResumeBringsTheSamePINBack(t *testing.T) {
	for _, invoked := range []string{"", "npx clubhouse.sh"} {
		t.Run("invoked as "+invoked, func(t *testing.T) {
			t.Setenv(update.InvokedEnv, invoked)
			everyEndMessageSaysResume(t)
		})
	}
}

func everyEndMessageSaysResume(t *testing.T) {
	t.Helper()
	root := NewRootCmd()
	var help bytes.Buffer
	root.SetArgs([]string{"end", "--help"})
	root.SetOut(&help)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{
		"help":   help.String(),
		"prompt": endPrompt("kx7m2p"),
		"ended":  endedText("kx7m2p", "/w"),
		"join":   noSessionText("kx7m2p"),
	}
	for name, txt := range texts {
		if strings.Contains(txt, "PIN stops working") && !strings.Contains(txt, "until") {
			t.Errorf("%s says the PIN stops working, as if for good:\n%s", name, txt)
		}
		if strings.Contains(txt, "PIN no longer works") {
			t.Errorf("%s says the PIN no longer works, as if for good:\n%s", name, txt)
		}
		resume := update.Club("resume")
		if name == "help" {
			resume = "club resume"
		}
		if !strings.Contains(txt, resume) {
			t.Errorf("%s doesn't say `%s` brings it back:\n%s", name, resume, txt)
		}
	}
	for _, name := range []string{"help", "prompt", "ended"} {
		if !strings.Contains(texts[name], "30 days") {
			t.Errorf("%s doesn't say how long resume works:\n%s", name, texts[name])
		}
	}
	for _, name := range []string{"prompt", "ended"} {
		if !strings.Contains(texts[name], "knock") {
			t.Errorf("%s doesn't say everyone else knocks again:\n%s", name, texts[name])
		}
	}
}
