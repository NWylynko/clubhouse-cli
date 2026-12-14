package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestEveryClubEndMessageSaysResumeBringsTheSamePINBack(t *testing.T) {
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
		if !strings.Contains(txt, "club resume") {
			t.Errorf("%s doesn't say `club resume` brings it back:\n%s", name, txt)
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
